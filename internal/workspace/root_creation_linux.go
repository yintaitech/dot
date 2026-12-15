//go:build linux

package workspace

import (
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

// rootCreation is a protected reservation made before the new live root
// exists. The root is first created in the trusted registry, its identity
// durably recorded, then moved into the reserved parent without replacement.
type rootCreation struct {
	Workspace  string    `json:"workspace_uuid"`
	Path       string    `json:"root_path"`
	Parent     diskRoot  `json:"parent"`
	Staged     *diskRoot `json:"staged_root"`
	Repository string    `json:"repository"`
	Strand     string    `json:"strand"`
	Revision   string    `json:"revision"`
	Principal  string    `json:"principal"`
	Authority  string    `json:"authority_binding"`
	Profile    string    `json:"profile_hint"`
}

func (r rootCreation) valid() bool {
	return validUUID(r.Workspace) && validAbsolute(r.Path) && r.Parent.valid() &&
		(r.Staged == nil || r.Staged.valid()) && validUUID(r.Repository) && validUUID(r.Strand) &&
		(r.Revision == "" || validUUID(r.Revision)) && validUUID(r.Principal) &&
		validBinding(r.Authority) && r.Profile != "" && len(r.Profile) <= 1024 &&
		history.ValidatePath(filepath.Base(r.Path)) == nil
}

func rootIfExists(parent *Root, name string) (*Root, error) {
	r, err := openChild(parent, name)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	return r, err
}
