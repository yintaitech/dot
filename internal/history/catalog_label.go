package history

import (
	"strings"
	"unicode/utf8"
)

// MaxCatalogLabelBytes bounds durable Repository and Strand labels, not locator syntax.
const MaxCatalogLabelBytes = 4096

func ValidCatalogLabel(s string) bool {
	return len(s) > 0 && len(s) <= MaxCatalogLabelBytes && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// ValidStrandName is the exact single-level directory name contract. Unlike
// Repository labels, names must be locally representable and unique per Repo.
const MaxStrandNameBytes = 255

func ValidStrandName(s string) bool {
	return len(s) <= MaxStrandNameBytes && !strings.Contains(s, "/") &&
		s != ".dot" && s != ".dotignore" && ValidateRelativePath(s) == nil
}
