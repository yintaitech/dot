//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

type armOptions struct {
	command, format, remote, name, repository, admin, principal, key, fingerprint string
	limit, after, confirm, features                                               string
}

func armRoute(args []string) int {
	if len(args) >= 2 && ((args[0] == "remote" && args[1] == "status") || (args[0] == "repository" && args[1] == "catalog")) {
		return 2
	}
	if len(args) >= 3 && args[0] == "admin" {
		if len(args) >= 4 && args[1] == "principal" && args[2] == "key" &&
			(args[3] == "add" || args[3] == "list" || args[3] == "revoke") && hasOption(args[4:], "--remote") {
			return 4
		}
		if args[1] == "authority" {
			return 3
		}
		if args[1] == "principal" && (args[2] == "create" || args[2] == "list" || args[2] == "retire" || args[2] == "list-retired") && hasOption(args[3:], "--remote") {
			return 3
		}
		if (args[1] == "namespace" || args[1] == "repository") && (args[2] == "list" || hasOption(args[3:], "--remote")) {
			return 3
		}
	}
	return 0
}
func exactARMUUID(s string) bool {
	id, e := history.ParseUUID(s)
	return e == nil && id != (history.UUID{})
}
func parseARMOptions(args []string, n int) (armOptions, error) {
	o := armOptions{command: strings.Join(args[:n], " "), format: "human"}
	for i := n; i < len(args)-1; i++ {
		if args[i] == "--format" && (args[i+1] == "json" || args[i+1] == "jsonl" || args[i+1] == "human") {
			o.format = args[i+1]
		}
	}
	seen := map[string]bool{}
	var form string
	for i := n; i < len(args); i += 2 {
		if i+1 == len(args) || seen[args[i]] || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[args[i]] = true
		switch args[i] {
		case "--format":
			form = args[i+1]
		case "--remote":
			o.remote = args[i+1]
		case "--name", "--namespace":
			o.name = args[i+1]
		case "--repository":
			o.repository = args[i+1]
		case "--admin":
			o.admin = args[i+1]
		case "--principal":
			o.principal = args[i+1]
		case "--key-file":
			o.key = args[i+1]
		case "--fingerprint":
			o.fingerprint = args[i+1]
		case "--limit":
			o.limit = args[i+1]
		case "--after":
			o.after = args[i+1]
		case "--features":
			o.features = args[i+1]
		case "--confirm":
			o.confirm = args[i+1]
		default:
			return o, store.ErrInvalidInput
		}
	}
	allowed := map[string][]string{
		"remote status":                {"--remote", "--features"},
		"repository catalog":           {"--remote", "--repository", "--name", "--features"},
		"admin namespace create":       {"--remote", "--name"},
		"admin namespace list":         {"--remote"},
		"admin repository create":      {"--remote", "--name", "--admin"},
		"admin repository list":        {"--remote", "--namespace"},
		"admin principal create":       {"--remote", "--name"},
		"admin principal list":         {"--remote", "--limit", "--after"},
		"admin principal list-retired": {"--remote", "--limit", "--after"},
		"admin principal retire":       {"--remote", "--principal", "--confirm"},
		"admin principal key add":      {"--remote", "--principal", "--key-file"},
		"admin principal key list":     {"--remote", "--principal"},
		"admin principal key revoke":   {"--remote", "--principal", "--fingerprint"},
		"admin authority grant":        {"--principal", "--key-file"},
		"admin authority list":         {},
		"admin authority revoke":       {"--principal", "--fingerprint"},
	}
	if _, ok := allowed[o.command]; !ok || (form != "" && form != "human" && form != "json" && form != "jsonl") {
		return o, store.ErrInvalidInput
	}
	valid := map[string]bool{"--format": true}
	for _, f := range allowed[o.command] {
		valid[f] = true
	}
	for f := range seen {
		if !valid[f] {
			return o, store.ErrInvalidInput
		}
	}
	if strings.HasPrefix(o.command, "admin authority") {
		if o.command != "admin authority list" && !exactARMUUID(o.principal) ||
			o.command == "admin authority grant" && o.key == "" ||
			o.fingerprint != "" && !hostconfig.ValidKeyFingerprint(o.fingerprint) {
			return o, store.ErrInvalidInput
		}
		return o, nil
	}
	if o.remote == "" || strings.ContainsAny(o.remote, "@:/") {
		return o, store.ErrInvalidInput
	}
	switch o.command {
	case "remote status":
		if o.features != "" && o.features != wire.ARMRetirementCapability && o.features != wire.CatalogMetadataFeature {
			return o, store.ErrInvalidInput
		}
	case "repository catalog":
		if o.features != "" && o.features != wire.CatalogMetadataFeature {
			return o, store.ErrInvalidInput
		}
		if (o.name == "") == (o.repository == "") || (o.name != "" && !wire.ValidRepositoryLocator(o.name)) ||
			(o.repository != "" && !exactARMUUID(o.repository)) {
			return o, store.ErrInvalidInput
		}
	case "admin principal key add", "admin principal key list", "admin principal key revoke":
		if !exactARMUUID(o.principal) || o.command == "admin principal key add" && o.key == "" ||
			o.command == "admin principal key revoke" && !hostconfig.ValidKeyFingerprint(o.fingerprint) {
			return o, store.ErrInvalidInput
		}
	case "admin principal create":
		if !wire.ValidARMPrincipalName(o.name) {
			return o, store.ErrInvalidInput
		}
	case "admin principal retire":
		if !exactARMUUID(o.principal) || o.confirm != o.principal {
			return o, store.ErrInvalidInput
		}
	case "admin principal list", "admin principal list-retired":
		if (wire.ARMRequest{Limit: o.limit}).PrincipalLimit() == 0 || (o.after != "" && !exactARMUUID(o.after)) {
			return o, store.ErrInvalidInput
		}
	case "admin namespace create":
		if !history.ValidRepositoryComponent(o.name) {
			return o, store.ErrInvalidInput
		}
	case "admin repository list":
		if o.name != "" && !history.ValidRepositoryComponent(o.name) {
			return o, store.ErrInvalidInput
		}
	case "admin repository create":
		if !wire.ValidRepositoryLocator(o.name) || !exactARMUUID(o.admin) {
			return o, store.ErrInvalidInput
		}
	}
	return o, nil
}
func armStatusCode(status string) int {
	switch status {
	case "OK":
		return 0
	case "INVALID_INPUT", "UNSUPPORTED":
		return 2
	case "DENIED_OR_UNAVAILABLE":
		return 3
	case "CONFLICT":
		return 4
	case "INTEGRITY_ERROR":
		return 6
	case "LIMIT_EXCEEDED", "RETRYABLE":
		return 8
	default:
		return 5
	}
}

type armEnvelope struct {
	Schema     string `json:"schema"`
	Command    string `json:"command"`
	Status     string `json:"status"`
	Reason     any    `json:"reason"`
	Outcome    any    `json:"authority_outcome"`
	LocalState any    `json:"local_state"`
	Binding    any    `json:"authority_binding"`
	Serving    any    `json:"serving_authority_binding"`
	Data       any    `json:"data"`
	Type       string `json:"type,omitempty"`
	ItemCount  string `json:"item_count,omitempty"`
}

func armOutput(o armOptions, e armEnvelope, items []any, scope any) int {
	return writeARMOutput(os.Stdout, os.Stderr, o, e, items, scope)
}
func writeARMOutput(out, diag io.Writer, o armOptions, e armEnvelope, items []any, scope any) int {
	e.Schema, e.Command = "dot-cli/1", o.command
	if e.Status != "OK" {
		e.Data = nil
	}
	exit := armStatusCode(e.Status)
	if o.format == "json" {
		raw, x := json.Marshal(e)
		if x != nil {
			return 5
		}
		if len(raw)+1 > 32<<20 {
			e.Status, e.Reason, e.Data = "LIMIT_EXCEEDED", "USE_JSONL", nil
			raw, x = json.Marshal(e)
			if x != nil {
				return 5
			}
			exit = 8
		}
		want := len(raw) + 1
		if n, x := out.Write(append(raw, '\n')); x != nil || n != want {
			return 5
		}
	} else if o.format == "jsonl" {
		w := json.NewEncoder(out)
		if exit != 0 {
			e.Type = "error"
			if w.Encode(e) != nil {
				return 5
			}
			return exit
		}
		e.Type, e.ItemCount, e.Data = "begin", strconv.Itoa(len(items)), scope
		if w.Encode(e) != nil {
			return 5
		}
		e.Type = "item"
		for _, item := range items {
			e.Data = item
			if w.Encode(e) != nil {
				return 5
			}
		}
		e.Type, e.Data = "complete", scope
		if w.Encode(e) != nil {
			return 5
		}
	} else {
		return writeARMHuman(out, diag, o, e, items, scope, exit)
	}
	return exit
}
func armItems[T any](items []T) []any {
	out := make([]any, len(items))
	for i, x := range items {
		out[i] = x
	}
	return out
}
func runARM(args []string, n int) int {
	o, err := parseARMOptions(args, n)
	e := armEnvelope{Status: "INVALID_INPUT"}
	finish := func(items []any, scope any) int { return armOutput(o, e, items, scope) }
	if err != nil {
		return finish(nil, nil)
	}
	if strings.HasPrefix(o.command, "admin authority ") {
		return runLocalARM(o)
	}
	e.Status = "UNKNOWN"
	e.Reason = "AUTHORITY_UNVERIFIED"
	p, stage, err := hostconfig.LoadCatalogClient(o.remote)
	if err != nil {
		return finish(nil, nil)
	}
	binding, err := p.Binding()
	if err != nil {
		return finish(nil, nil)
	}
	e.Binding = binding
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	if o.command == "repository catalog" {
		if p.User == "dot-admin" {
			e.Status, e.Reason = "INVALID_INPUT", "ORDINARY_PROFILE_REQUIRED"
			return finish(nil, nil)
		}
		q := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, Name: o.name, RepositoryID: o.repository}
		if o.features == wire.CatalogMetadataFeature {
			q.Operation = wire.RepositoryCatalogMetadataOperation
		}
		r, x := sshtransport.RunCatalog(ctx, p, binding, q, stage)
		if x != nil {
			switch {
			case errors.Is(x, wire.ErrLogDenied):
				e.Status, e.Reason, e.Serving = "DENIED_OR_UNAVAILABLE", nil, binding
			case errors.Is(x, wire.ErrLogIntegrity):
				e.Status, e.Reason, e.Serving = "INTEGRITY_ERROR", nil, binding
			case errors.Is(x, wire.ErrLogLimit):
				e.Status, e.Reason, e.Serving = "LIMIT_EXCEEDED", nil, binding
			}
			return finish(nil, nil)
		}
		e.Status, e.Reason, e.Serving = "OK", nil, binding
		e.Data = map[string]any{"repository": r.Repository, "strands": r.Strands}
		return finish(armItems(r.Strands), r.Repository)
	}
	op := map[string]string{
		"remote status":        "arm_status",
		"admin namespace list": "arm_namespace_list", "admin namespace create": "arm_namespace_create",
		"admin repository list": "arm_repository_list", "admin repository create": "arm_repository_create",
		"admin principal list": "arm_principal_list", "admin principal create": "arm_principal_create",
		"admin principal retire": "arm_principal_retire", "admin principal list-retired": "arm_principal_list_retired",
		"admin principal key add": "arm_key_add", "admin principal key list": "arm_key_list", "admin principal key revoke": "arm_key_revoke",
	}[o.command]
	management := p.User == "dot-admin"
	if op != "arm_status" && !management {
		e.Status, e.Reason = "INVALID_INPUT", "MANAGEMENT_PROFILE_REQUIRED"
		return finish(nil, nil)
	}
	q := wire.ARMRequest{Operation: op, AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, Name: o.name, Admin: o.admin, Limit: o.limit, After: o.after}
	if op == "arm_principal_retire" {
		q.TargetPrincipal = o.principal
	}
	if q.Key() {
		q.TargetPrincipal, q.Fingerprint = o.principal, o.fingerprint
		if op == "arm_key_add" {
			k, x := hostconfig.ReadPrincipalPublicKey(o.key)
			if x != nil {
				e.Status, e.Reason = "INVALID_INPUT", nil
				return finish(nil, nil)
			}
			q.PublicKey = k.PublicBlob()
		}
	}
	retirement := op == "arm_principal_retire" || op == "arm_principal_list_retired"
	status := func(ctx context.Context, probe wire.ARMRequest, features bool) (wire.ARMResult, bool, error) {
		if features {
			probe.FeatureSet = wire.ARMRetirementCapability
			probeCtx, done := context.WithTimeout(ctx, 5*time.Second)
			r, sent, err := sshtransport.RunARM(probeCtx, p, probe, stage, management)
			done()
			if err == nil {
				return r, sent, nil
			}
			// v1.0.0 rejects the opt-in field. Only a complete, pinned legacy
			// status can establish basic availability; it cannot enable retirement.
			probe.FeatureSet = ""
		}
		return sshtransport.RunARM(ctx, p, probe, stage, management)
	}
	if q.Principal() || q.Key() {
		probe := wire.ARMRequest{Operation: "arm_status", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID}
		r, _, err := status(ctx, probe, retirement)
		if err != nil {
			return finish(nil, nil)
		}
		e.Serving = binding
		if r.Status != "OK" {
			e.Status, e.Reason = r.Status, nil
			return finish(nil, nil)
		}
		capability, reason := wire.ARMPrincipalCapability, "PRINCIPAL_MANAGEMENT_NOT_ADVERTISED"
		if retirement {
			capability, reason = wire.ARMRetirementCapability, "PRINCIPAL_RETIREMENT_NOT_ADVERTISED"
		} else if q.Key() {
			capability, reason = wire.ARMKeyCapability, "ORDINARY_KEY_MANAGEMENT_NOT_ADVERTISED"
		}
		if r.Remote == nil || !slices.Contains(r.Remote.Capabilities, capability) {
			e.Status, e.Reason = "UNSUPPORTED", reason
			return finish(nil, nil)
		}
	}
	var r wire.ARMResult
	var sent bool
	var x error
	if op == "arm_status" {
		if o.features == wire.CatalogMetadataFeature {
			if management {
				e.Status, e.Reason = "INVALID_INPUT", "ORDINARY_PROFILE_REQUIRED"
				return finish(nil, nil)
			}
			// An explicit metadata probe must not reinterpret a protocol or
			// identity failure as successful legacy capability discovery.
			q.FeatureSet = wire.CatalogMetadataFeature
			r, sent, x = sshtransport.RunARM(ctx, p, q, stage, false)
		} else {
			r, sent, x = status(ctx, q, management && o.features == wire.ARMRetirementCapability)
		}
	} else {
		r, sent, x = sshtransport.RunARM(ctx, p, q, stage, management)
	}
	if x != nil {
		if sent {
			e.Reason, e.Serving = "INCOMPLETE", binding
		}
		if sent && q.Mutation() {
			e.Outcome = "UNKNOWN"
		}
		return finish(nil, nil)
	}
	e.Status, e.Reason, e.Serving = r.Status, nil, binding
	if q.Mutation() {
		switch r.Status {
		case "OK":
			e.Outcome = "ACCEPTED"
		case "CONFLICT", "DENIED_OR_UNAVAILABLE", "LIMIT_EXCEEDED", "RETRYABLE", "INTEGRITY_ERROR":
			e.Outcome = "NOT_ACCEPTED"
		default:
			e.Outcome = "UNKNOWN"
		}
	}
	if e.Status != "OK" {
		return finish(nil, nil)
	}
	if r.Remote != nil {
		e.Data = r.Remote
		return finish([]any{r.Remote}, nil)
	}
	if r.PrincipalPage != nil {
		page := r.PrincipalPage
		if q.Mutation() {
			e.Data = page.Principals[0]
		} else {
			e.Data = page
		}
		var meta any
		if !q.Mutation() {
			meta = map[string]string{"next_after": page.NextAfter}
		}
		return finish(armItems(page.Principals), meta)
	}
	if r.Keys != nil {
		e.Data = *r.Keys
		return finish(armItems(*r.Keys), map[string]string{"principal_id": q.TargetPrincipal})
	}
	scope := map[string]string{}
	if op == "arm_repository_list" && o.name != "" {
		scope["namespace"] = o.name
	}
	if q.Mutation() {
		e.Data = r.Items[0]
	} else {
		e.Data = r.Items
	}
	return finish(armItems(r.Items), scope)
}
func runLocalARM(o armOptions) int {
	e := armEnvelope{Status: "DENIED_OR_UNAVAILABLE"}
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		return armOutput(o, e, nil, nil)
	}
	op := strings.TrimPrefix(o.command, "admin authority ")
	var key hostconfig.PrincipalKey
	var err error
	var active func() error
	if op == "grant" {
		key, err = hostconfig.ReadPrincipalPublicKey(o.key)
		if err != nil {
			e.Status = "INVALID_INPUT"
			return armOutput(o, e, nil, nil)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		c, err := principalBootstrap(ctx)
		if err != nil {
			return armOutput(o, e, nil, nil)
		}
		defer c.Close(context.Background())
		id, _ := history.ParseUUID(o.principal)
		active = func() error { return store.RequireActivePrincipal(ctx, c, id) }
	}
	keys, err := hostconfig.ManageAuthorityKeys(op, o.principal, key, o.fingerprint, active)
	switch {
	case err == nil:
		e.Status, e.Data = "OK", keys
	case errors.Is(err, hostconfig.ErrKeyConflict):
		e.Status = "CONFLICT"
	case errors.Is(err, hostconfig.ErrManagementBusy):
		e.Status = "RETRYABLE"
	case errors.Is(err, hostconfig.ErrKeyUncertain):
		e.Status, e.Reason = "UNKNOWN", "INCOMPLETE"
	}
	return armOutput(o, e, armItems(keys), nil)
}
