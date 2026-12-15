//go:build linux

package workspace

import (
	"context"

	"github.com/yintaitech/dot/internal/history"
)

type FrozenKey struct {
	Repository string `json:"repository_id"`
	Strand     string `json:"strand_id"`
	Owner      string `json:"owner_principal_id"`
	Request    string `json:"request_id"`
}

type FrozenValidationView struct {
	BasePath           string `json:"base_path"`
	CandidatePath      string `json:"candidate_path"`
	BaseManifestDigest string `json:"base_manifest_digest"`
	AssetDigest        string `json:"asset_digest"`
}

type FrozenAsset struct {
	Path    string          `json:"path"`
	Asset   string          `json:"asset_id,omitempty"`
	Version string          `json:"version_id,omitempty"`
	Content ObservedContent `json:"content"`
}

type FreezeResult struct {
	BindingVersion     int                  `json:"binding_version"`
	AuthorityBinding   string               `json:"authority_binding"`
	RequestKey         FrozenKey            `json:"request_key"`
	BaseRevision       string               `json:"base_revision_id"`
	BaseSequence       string               `json:"base_sequence"`
	BaseManifestDigest string               `json:"base_manifest_digest"`
	AssetDigest        string               `json:"asset_digest"`
	Changes            []ObservedChange     `json:"changes"`
	Expansion          []string             `json:"ignore_expansion"`
	CandidateManifest  []FrozenAsset        `json:"candidate_manifest"`
	CandidateCount     string               `json:"candidate_count"`
	CandidateComplete  bool                 `json:"candidate_complete"`
	ValidationView     FrozenValidationView `json:"validation_view"`
}

// FreezeWorkspace is the trusted-editor local coordinator. No remote
// transport is used. The original association comes from the verified
// registry and the previously authenticated base. No approval is implied.
func FreezeWorkspace(ctx context.Context, regPath string, regID RootIdentity, path string) (FreezeResult, error) {
	var zero FreezeResult
	id, err := ObserveRoot(path)
	if err != nil {
		return zero, err
	}
	live, err := OpenRoot(path, id)
	if err != nil {
		return zero, err
	}
	defer live.Close()
	d, err := openInitialCheckout(regPath, regID, live)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	raw, err := d.ReadRecord()
	if err != nil {
		return zero, err
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Base == nil {
		return zero, ErrUnsafe
	}
	v, err := localFreeze(ctx, d, live, s.Workspace)
	if err != nil {
		return zero, err
	}
	base, err := readBase(ctx, d, s)
	if err != nil {
		return zero, err
	}
	m := v.Package
	result := FreezeResult{
		BindingVersion: m.Binding, AuthorityBinding: m.Authority,
		RequestKey:   FrozenKey{Repository: m.Repository, Strand: m.Strand, Owner: m.Owner, Request: m.Request},
		BaseRevision: m.Base.Revision, BaseSequence: m.Base.Sequence, BaseManifestDigest: m.Base.ManifestDigest,
		AssetDigest: m.Asset, Expansion: m.Expansion, Changes: []ObservedChange{},
		CandidateManifest: []FrozenAsset{}, CandidateCount: decimalText(uint64(len(m.Candidate))), CandidateComplete: true,
		ValidationView: FrozenValidationView{v.BasePath, v.CandidatePath, m.Base.ManifestDigest, m.Asset},
	}
	candidates := map[string]FrozenAsset{}
	for _, item := range m.Candidate {
		a := FrozenAsset{Path: item.Path, Asset: item.Asset, Version: item.Version,
			Content: ObservedContent{Length: item.Length, Digest: item.Digest}}
		result.CandidateManifest = append(result.CandidateManifest, a)
		candidates[item.Path] = a
	}
	for _, c := range v.Changes {
		a := ObservedChange{Path: c.Path}
		before, old := base[c.Path]
		after, now := candidates[c.Path]
		switch c.Operation {
		case 1:
			a.Operation = "ADD"
		case 2:
			a.Operation = "MODIFY"
		case 3:
			a.Operation = "DELETE"
		default:
			return zero, history.ErrIntegrity
		}
		if old {
			a.Old = &ObservedEntry{Asset: uuidText(before.Entry.Asset), Version: uuidText(before.Entry.Version),
				Content: ObservedContent{Length: decimalText(before.Entry.Content.Length), Digest: digestText(before.Bytes)}}
		}
		if now {
			a.New = &after.Content
		}
		result.Changes = append(result.Changes, a)
	}
	return result, nil
}
