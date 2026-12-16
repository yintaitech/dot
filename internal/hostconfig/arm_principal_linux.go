//go:build linux

package hostconfig

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const armC1File = "arm-01c.json"

// ARMPrincipalEnabled reads only the fixed protected opt-in. Bad or missing C
// config never disables an otherwise valid B lane. C1 neither launches a
// helper nor advertises the independent key capability.
func ARMPrincipalEnabled(authority, activation string) bool {
	p, _ := loadARMFeatureGates(authority, activation)
	return p
}

func loadARMFeatureGates(authority, activation string) (bool, string) {
	dir, e := openRootDir("/etc/dot")
	if e != nil {
		return false, ""
	}
	defer unix.Close(dir)
	f, e := openRootFile(dir, armC1File, 0022)
	if e != nil {
		return false, ""
	}
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&07777 != 0644 {
		return false, ""
	}
	raw, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil {
		return false, ""
	}
	return parseARMFeatureGates(raw, authority, activation)
}
func parseARMPrincipalGate(raw []byte, authority, activation string) bool {
	p, _ := parseARMFeatureGates(raw, authority, activation)
	return p
}

func parseARMFeatureGates(raw []byte, authority, activation string) (bool, string) {
	if len(raw) == 0 || len(raw) > 4096 || !utf8.Valid(raw) {
		return false, ""
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	v, e := d.Token()
	if e != nil || v != json.Delim('{') {
		return false, ""
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		v, e = d.Token()
		name, ok := v.(string)
		if e != nil || !ok || fields[name] != nil {
			return false, ""
		}
		switch name {
		case "version", "authority_id", "activation_id", "principal_management", "ordinary_key_management", "helper_sha256":
		default:
			return false, ""
		}
		var field json.RawMessage
		if d.Decode(&field) != nil {
			return false, ""
		}
		fields[name] = field
	}
	v, e = d.Token()
	if e != nil || v != json.Delim('}') {
		return false, ""
	}
	if _, e = d.Token(); e != io.EOF {
		return false, ""
	}
	read := func(k string) (s string) {
		if json.Unmarshal(fields[k], &s) != nil {
			return ""
		}
		return s
	}
	if read("version") != "1" || !validUUID(authority) || !validUUID(activation) ||
		read("authority_id") != authority || read("activation_id") != activation {
		return false, ""
	}
	if s := string(fields["principal_management"]); s != "true" && s != "false" {
		return false, ""
	}
	digest := ""
	switch string(fields["ordinary_key_management"]) {
	case "true":
		digest = read("helper_sha256")
		h, e := hex.DecodeString(digest)
		if e != nil || len(h) != 32 || hex.EncodeToString(h) != digest {
			return false, ""
		}
	case "false":
		if fields["helper_sha256"] != nil {
			return false, ""
		}
	default:
		return false, ""
	}
	return string(fields["principal_management"]) == "true", digest
}
