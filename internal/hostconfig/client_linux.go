//go:build linux

package hostconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/workspace"
	"golang.org/x/sys/unix"
)

const ClientConfigPath = "/etc/dot/client.json"

type clientConfig struct {
	UID             uint32
	Registry        string
	RegistryID      workspace.RootIdentity
	Stage           string
	WorkspaceParent string
	DefaultProfile  string
}

// parseClientObject requires exact flat fields, rejecting duplicate keys,
// missing/unknown keys and any trailing object. All values are strings.
func parseClientObject(raw []byte, keys ...string) (map[string]string, error) {
	if len(raw) == 0 || len(raw) > 16384 || !utf8.Valid(raw) {
		return nil, ErrConfig
	}
	allowed := map[string]bool{}
	for _, key := range keys {
		allowed[key] = true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil, ErrConfig
	}
	out := map[string]string{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || !allowed[key] {
			return nil, ErrConfig
		}
		if _, exists := out[key]; exists {
			return nil, ErrConfig
		}
		var v json.RawMessage
		var s string
		if dec.Decode(&v) != nil || len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil ||
			strings.ContainsRune(s, 0) || strings.ContainsRune(s, '\uFFFD') {
			return nil, ErrConfig
		}
		out[key] = s
	}
	token, err = dec.Token()
	if err != nil || token != json.Delim('}') || len(out) != len(keys) {
		return nil, ErrConfig
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, ErrConfig
	}
	return out, nil
}

func configDecimal(s string, bits int) (uint64, error) {
	n, err := strconv.ParseUint(s, 10, bits)
	if err != nil || strconv.FormatUint(n, 10) != s {
		return 0, ErrConfig
	}
	return n, nil
}

func clientPath(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && s != "/" && !strings.ContainsRune(s, 0)
}

func separateClientPaths(a, b string) bool {
	return a != b && !strings.HasPrefix(a, b+"/") && !strings.HasPrefix(b, a+"/")
}

func profileName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := range s {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func parseClient(raw []byte) (clientConfig, error) {
	m, err := parseClientObject(raw, "version", "mode", "uid", "registry", "device", "inode", "mount", "stage", "workspace_parent", "default_profile")
	if err != nil || m["version"] != "1" || m["mode"] != "trusted-editor" {
		return clientConfig{}, ErrConfig
	}
	uid, uerr := configDecimal(m["uid"], 32)
	dev, derr := configDecimal(m["device"], 64)
	ino, ierr := configDecimal(m["inode"], 64)
	mount, merr := configDecimal(m["mount"], 64)
	if uerr != nil || derr != nil || ierr != nil || merr != nil || uid == 0 || uid == 4294967295 || ino == 0 || mount == 0 {
		return clientConfig{}, ErrConfig
	}
	c := clientConfig{
		UID: uint32(uid), Registry: m["registry"], Stage: m["stage"], WorkspaceParent: m["workspace_parent"],
		RegistryID: workspace.RootIdentity{Device: dev, Inode: ino, Mount: mount}, DefaultProfile: m["default_profile"],
	}
	if !clientPath(c.Registry) || !clientPath(c.Stage) || !clientPath(c.WorkspaceParent) || !profileName(c.DefaultProfile) ||
		!separateClientPaths(c.Registry, c.Stage) || !separateClientPaths(c.Registry, c.WorkspaceParent) ||
		!separateClientPaths(c.Stage, c.WorkspaceParent) {
		return clientConfig{}, ErrConfig
	}
	return c, nil
}

func parseClientProfile(raw []byte) (sshtransport.Profile, error) {
	m, err := parseClientObject(raw, "host", "port", "user", "identity_file", "host_key", "authority_id", "activation_id", "principal_id")
	if err != nil {
		return sshtransport.Profile{}, err
	}
	port, err := configDecimal(m["port"], 16)
	if err != nil {
		return sshtransport.Profile{}, err
	}
	p := sshtransport.Profile{
		Host: m["host"], Port: uint16(port), User: m["user"], IdentityFile: m["identity_file"],
		HostKey: m["host_key"], AuthorityID: m["authority_id"], ActivationID: m["activation_id"], PrincipalID: m["principal_id"],
	}
	if _, err := p.Binding(); err != nil {
		return sshtransport.Profile{}, ErrConfig
	}
	return p, nil
}

func readClientFile(dir, name string) ([]byte, error) {
	fd, err := openRootDir(dir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	f, err := openRootFile(fd, name, 0137)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 16385))
}

// A trusted operator provisions the private directories under root-owned
// parents. Mode checks are an additional check, not a proof of Agent
// isolation. The client mode deliberately permits only a trusted editor.
func checkPrivateClientPath(path string, uid uint32, directory bool) error {
	if !clientPath(path) {
		return ErrConfig
	}
	parent, err := openRootDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	flags := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(parent, filepath.Base(path), flags, 0)
	if err != nil {
		return ErrConfig
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uid {
		return ErrConfig
	}
	if directory {
		if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0777 != 0700 {
			return ErrConfig
		}
	} else if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 || st.Nlink != 1 {
		return ErrConfig
	}
	return nil
}

// LoadCheckoutClient loads fixed root-owned configuration. CLI selects
// only a profile alias and a direct child of the trusted work
// parent; no option/environment can override protected state or key paths.
// Agent mount isolation is not enabled in this trusted-editor adapter.
func LoadCheckoutClient(alias, root string) (workspace.CheckoutHost, error) {
	var zero workspace.CheckoutHost
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) {
		return zero, ErrConfig
	}
	if alias == "" {
		alias = c.DefaultProfile
	}
	alias, err = selectClientProfile(alias)
	if err != nil || !clientPath(root) {
		return zero, ErrConfig
	}
	for _, path := range []string{c.Registry, c.Stage, c.WorkspaceParent} {
		if err := checkPrivateClientPath(path, c.UID, true); err != nil {
			return zero, err
		}
	}
	parentID, err := workspace.ObserveRoot(c.WorkspaceParent)
	if err != nil || parentID.Device != c.RegistryID.Device || parentID.Mount != c.RegistryID.Mount {
		return zero, ErrConfig
	}
	parentPath := c.WorkspaceParent
	if filepath.Dir(root) != c.WorkspaceParent {
		if filepath.Dir(filepath.Dir(root)) != c.WorkspaceParent {
			return zero, ErrConfig
		}
		parentID, err = workspace.CollectionParent(c.Registry, c.RegistryID, root, alias)
		if err != nil {
			return zero, err
		}
		parentPath = filepath.Dir(root)
	}
	// Existing roots must be ordinary private directories; missing roots
	// are created only by the durable registry reservation coordinator.
	parent, err := unix.Open(parentPath, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return zero, ErrConfig
	}
	defer unix.Close(parent)
	var st unix.Stat_t
	if err := unix.Fstatat(parent, filepath.Base(root), &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != c.UID || st.Mode&0777 != 0700 {
			return zero, ErrConfig
		}
	} else if err != unix.ENOENT {
		return zero, ErrConfig
	}
	id, err := workspace.ObserveRoot(c.Registry)
	if err != nil || id != c.RegistryID {
		return zero, ErrConfig
	}
	raw, err = readClientFile("/etc/dot/profiles", alias+".json")
	if err != nil {
		return zero, ErrConfig
	}
	p, err := parseClientProfile(raw)
	if err != nil || checkPrivateClientPath(p.IdentityFile, c.UID, false) != nil ||
		!separateClientPaths(p.IdentityFile, c.WorkspaceParent) {
		return zero, ErrConfig
	}
	p, err = attachSuccession(p)
	if err != nil {
		return zero, err
	}
	return workspace.CheckoutHost{
		RegistryPath: c.Registry, RegistryID: c.RegistryID, StageDir: c.Stage,
		WorkspaceParent: parentPath, WorkspaceParentID: parentID, ProfileName: alias, Profile: p,
	}, nil
}

func LocateRegisteredWorkspace(path string, implicit bool) (workspace.CheckoutSelection, string, bool, error) {
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return workspace.CheckoutSelection{}, "", false, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Registry, c.UID, true) != nil {
		return workspace.CheckoutSelection{}, "", false, ErrConfig
	}
	return workspace.LocateRegisteredWorkspace(c.Registry, c.RegistryID, path, implicit)
}

// A user@host locator is a selector of one already trusted profile,
// never an endpoint constructed from untrusted command-line text.
func selectClientProfile(selector string) (string, error) {
	if profileName(selector) {
		return selector, nil
	}
	user, host, ok := strings.Cut(selector, "@")
	if !ok || user == "" || host == "" || strings.ContainsAny(host, "@/:") {
		return "", ErrConfig
	}
	dir, err := openRootDir("/etc/dot/profiles")
	if err != nil {
		return "", ErrConfig
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", ErrConfig
	}
	f := os.NewFile(uintptr(fd), "profiles")
	defer f.Close()
	names, err := f.Readdirnames(257)
	if err != nil && err != io.EOF || len(names) > 256 {
		return "", ErrConfig
	}
	match := ""
	for _, name := range names {
		alias, ok := strings.CutSuffix(name, ".json")
		if !ok || !profileName(alias) {
			continue
		}
		raw, err := readClientFile("/etc/dot/profiles", name)
		if err != nil {
			return "", err
		}
		p, err := parseClientProfile(raw)
		if err != nil {
			return "", err
		}
		if p.User == user && p.Host == host {
			if match != "" {
				return "", ErrConfig
			}
			match = alias
		}
	}
	if match == "" {
		return "", ErrConfig
	}
	return match, nil
}

func ObserveLocalWorkspace(ctx context.Context, path string, implicit bool) (workspace.WorkspaceObservation, error) {
	var zero workspace.WorkspaceObservation
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Registry, c.UID, true) != nil {
		return zero, ErrConfig
	}
	q, _, found, err := workspace.LocateRegisteredWorkspace(c.Registry, c.RegistryID, path, implicit)
	if err != nil {
		return zero, err
	}
	if !found {
		return zero, workspace.ErrUnsafe
	}
	// No remote profile or key load: local reads are still available
	// when the original authority is offline or revokes remote access.
	return workspace.ObserveWorkspace(ctx, c.Registry, c.RegistryID, q.Root)
}

func FreezeLocalWorkspace(ctx context.Context, path string, implicit bool) (workspace.FreezeResult, error) {
	var zero workspace.FreezeResult
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Registry, c.UID, true) != nil {
		return zero, ErrConfig
	}
	q, _, found, err := workspace.LocateRegisteredWorkspace(c.Registry, c.RegistryID, path, implicit)
	if err != nil {
		return zero, err
	}
	if !found {
		return zero, workspace.ErrUnsafe
	}
	return workspace.FreezeWorkspace(ctx, c.Registry, c.RegistryID, q.Root)
}

// LoadRecoveryClient needs no workspace or existing registry. Only a
// trusted configured profile, private stage and credential are selected.
func LoadRecoveryClient(alias string) (sshtransport.Profile, string, error) {
	var zero sshtransport.Profile
	if !profileName(alias) {
		return zero, "", ErrConfig
	}
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, "", ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Stage, c.UID, true) != nil {
		return zero, "", ErrConfig
	}
	raw, err = readClientFile("/etc/dot/profiles", alias+".json")
	if err != nil {
		return zero, "", ErrConfig
	}
	p, err := parseClientProfile(raw)
	if err != nil || checkPrivateClientPath(p.IdentityFile, c.UID, false) != nil ||
		!separateClientPaths(p.IdentityFile, c.WorkspaceParent) {
		return zero, "", ErrConfig
	}
	p, err = attachSuccession(p)
	if err != nil {
		return zero, "", err
	}
	return p, c.Stage, nil
}

func LoadRegisteredClient(path, remote string, implicit bool) (workspace.CheckoutHost, workspace.CheckoutSelection, error) {
	q, profile, found, err := LocateRegisteredWorkspace(path, implicit)
	if err != nil {
		return workspace.CheckoutHost{}, q, err
	}
	if !found {
		return workspace.CheckoutHost{}, q, workspace.ErrUnsafe
	}
	if remote != "" {
		profile = remote
	}
	h, err := LoadCheckoutClient(profile, q.Root)
	return h, q, err
}

// LoadHistoryClient selects an explicit authorized scope or the original
// registered scope, without scanning or changing the workspace.
func LoadHistoryClient(path, remote string, implicit bool, repository, strand string) (sshtransport.Profile, string, string, string, string, error) {
	var zero sshtransport.Profile
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, "", "", "", "", ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) {
		return zero, "", "", "", "", ErrConfig
	}
	original := ""
	if repository == "" && strand == "" {
		if checkPrivateClientPath(c.Registry, c.UID, true) != nil {
			return zero, "", "", "", "", ErrConfig
		}
		q, hint, binding, found, err := workspace.LocateReadScope(c.Registry, c.RegistryID, path, implicit)
		if err != nil {
			return zero, "", "", "", "", err
		}
		if !found {
			return zero, "", "", "", "", workspace.ErrUnsafe
		}
		repository, strand, original = q.Repository, q.Strand, binding
		if remote == "" {
			remote = hint
		}
	} else if repository == "" || strand == "" {
		return zero, "", "", "", "", ErrConfig
	}
	if remote == "" {
		remote = c.DefaultProfile
	}
	alias, err := selectClientProfile(remote)
	if err != nil {
		return zero, "", "", "", "", ErrConfig
	}
	p, stage, err := LoadRecoveryClient(alias)
	if err != nil {
		return zero, "", "", "", "", err
	}
	binding, err := p.Binding()
	if err != nil || original != "" && !p.AllowsOriginal(original) {
		return zero, "", "", "", "", sshtransport.ErrAuthority
	}
	if original == "" {
		original = binding
	}
	return p, stage, original, repository, strand, nil
}

// Export paths are explicit user output, never protected registry,
// credentials, configuration or private transfer staging.
func CheckExportPath(path, identity string) error {
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || !clientPath(path) {
		return ErrConfig
	}
	for _, protected := range []string{c.Registry, c.Stage, identity, "/etc/dot"} {
		if !separateClientPaths(path, protected) {
			return ErrConfig
		}
	}
	// A selected key's parent may also contain legitimate export
	// directories. Protect the exact credentials of ALL trusted profiles,
	// not their entire common parent. Enumeration is bounded and fails closed.
	dir, err := openRootDir("/etc/dot/profiles")
	if err != nil {
		return ErrConfig
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrConfig
	}
	f := os.NewFile(uintptr(fd), "profiles")
	defer f.Close()
	names, err := f.Readdirnames(257)
	if err != nil && err != io.EOF || len(names) > 256 {
		return ErrConfig
	}
	for _, name := range names {
		alias, ok := strings.CutSuffix(name, ".json")
		if !ok || !profileName(alias) {
			continue
		}
		raw, err := readClientFile("/etc/dot/profiles", name)
		if err != nil {
			return ErrConfig
		}
		p, err := parseClientProfile(raw)
		if err != nil || !separateClientPaths(path, p.IdentityFile) {
			return ErrConfig
		}
	}
	return nil
}

// Catalog selection is independent of any workspace. Only an installed
// trusted profile can select the endpoint and principal.
func LoadCatalogClient(remote string) (sshtransport.Profile, string, error) {
	var zero sshtransport.Profile
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return zero, "", ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) {
		return zero, "", ErrConfig
	}
	if remote == "" {
		remote = c.DefaultProfile
	}
	alias, err := selectClientProfile(remote)
	if err != nil {
		return zero, "", err
	}
	return LoadRecoveryClient(alias)
}

func LocalCollectionProfile(path string) (string, bool, error) {
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return "", false, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Registry, c.UID, true) != nil {
		return "", false, ErrConfig
	}
	return workspace.CollectionProfile(c.Registry, c.RegistryID, path)
}
func ObserveLocalCollection(ctx context.Context, path string) (workspace.CollectionResult, bool, error) {
	raw, err := readClientFile("/etc/dot", "client.json")
	if err != nil {
		return workspace.CollectionResult{}, false, ErrConfig
	}
	c, err := parseClient(raw)
	if err != nil || c.UID != uint32(os.Geteuid()) || checkPrivateClientPath(c.Registry, c.UID, true) != nil {
		return workspace.CollectionResult{}, false, ErrConfig
	}
	return workspace.CollectionStatus(ctx, c.Registry, c.RegistryID, path)
}

// Registry setup is restricted to the configured trusted client UID. This
// command has no argument that can override the protected directory.
func ClientRegistry(ctx context.Context, initialize bool) error {
	raw, e := readClientFile("/etc/dot", "client.json")
	if e != nil {
		return ErrConfig
	}
	c, e := parseClient(raw)
	if e != nil || c.UID != uint32(os.Geteuid()) {
		return ErrConfig
	}
	for _, p := range []string{c.Registry, c.Stage, c.WorkspaceParent} {
		if checkPrivateClientPath(p, c.UID, true) != nil {
			return ErrConfig
		}
	}
	id, e := workspace.ObserveRoot(c.Registry)
	if e != nil || id != c.RegistryID {
		return ErrConfig
	}
	if !initialize {
		return workspace.VerifyRegistryV2(ctx, c.Registry, id)
	}
	// No live old workspaces or unaccounted protected stage may be silently
	// treated as a clean v2 deployment.
	for _, p := range []string{c.WorkspaceParent, c.Stage} {
		got, e := workspace.ObserveRoot(p)
		if e != nil || got.Device != id.Device || got.Mount != id.Mount {
			return ErrConfig
		}
		r, e := workspace.OpenRoot(p, got)
		if e != nil {
			return ErrConfig
		}
		_, e = r.List(".", 0)
		r.Close()
		if e != nil {
			return ErrConfig
		}
	}
	return workspace.InitializeRegistryV2(ctx, c.Registry, id)
}
