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
