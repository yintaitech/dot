package wire

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	ARMPrincipalNameBytes   = 1024
	ARMPrincipalDefaultPage = 1000
	ARMPrincipalMaxPage     = 4096
	ARMPrincipalCapability  = "principal_management"
	ARMKeyCapability        = "ordinary_key_management"
)

type ARMPrincipal struct {
	PrincipalID  string `json:"principal_id"`
	Name         string `json:"display_label"`
	LabelOmitted bool   `json:"display_label_omitted,omitempty"`
	LabelBytes   int32  `json:"display_label_bytes,omitempty"`
}
type ARMPrincipalPage struct {
	Principals []ARMPrincipal `json:"principals"`
	NextAfter  string         `json:"next_after"`
}

func ValidARMPrincipalName(name string) bool {
	return name != "" && validARMReadLabel(name)
}

// Older databases may contain an explicitly empty display label. Preserve
// that exact value and stable UUID on reads, without admitting new empties.
func validARMReadLabel(name string) bool {
	return len(name) <= ARMPrincipalNameBytes && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

func (q ARMRequest) Principal() bool {
	return q.Operation == "arm_principal_create" || q.Operation == "arm_principal_list" || q.Operation == "arm_principal_retire" || q.Operation == "arm_principal_list_retired"
}

func (q ARMRequest) PrincipalLimit() int {
	if q.Limit == "" {
		return ARMPrincipalDefaultPage
	}
	n, e := strconv.Atoi(q.Limit)
	if e != nil || n < 1 || n > ARMPrincipalMaxPage || strconv.Itoa(n) != q.Limit {
		return 0
	}
	return n
}
func (q ARMRequest) validPrincipal() bool {
	if q.Admin != "" {
		return false
	}
	if q.Operation == "arm_principal_retire" {
		return q.Name == "" && q.Limit == "" && q.After == "" && uuid(q.TargetPrincipal)
	}
	if q.TargetPrincipal != "" {
		return false
	}
	if q.Operation == "arm_principal_create" {
		return q.Limit == "" && q.After == "" && ValidARMPrincipalName(q.Name)
	}
	return (q.Operation == "arm_principal_list" || q.Operation == "arm_principal_list_retired") && q.Name == "" &&
		(q.After == "" || uuid(q.After)) && q.PrincipalLimit() > 0
}

func (p ARMPrincipalPage) valid(q ARMRequest) bool {
	if p.Principals == nil || len(p.Principals) > q.PrincipalLimit() {
		return false
	}
	if q.Operation == "arm_principal_retire" {
		return len(p.Principals) == 1 && p.NextAfter == "" && p.Principals[0] == (ARMPrincipal{PrincipalID: q.TargetPrincipal})
	}
	if q.Operation == "arm_principal_create" && (len(p.Principals) != 1 || p.NextAfter != "") {
		return false
	}
	last := q.After
	for _, x := range p.Principals {
		if !uuid(x.PrincipalID) || x.PrincipalID <= last {
			return false
		}
		if x.LabelOmitted {
			if x.Name != "" || x.LabelBytes <= ARMPrincipalNameBytes || q.Mutation() {
				return false
			}
		} else if !validARMReadLabel(x.Name) || x.LabelBytes != 0 || (q.Mutation() && (!ValidARMPrincipalName(x.Name) || x.Name != q.Name)) {
			return false
		}
		last = x.PrincipalID
	}
	return p.NextAfter == "" || (len(p.Principals) == q.PrincipalLimit() && p.NextAfter == last)
}

// C understands exactly the four approved management capability subsets.
// This only validates a server advertisement; C1 does not implement key ops.
func ARMFeatureCapabilities(lane string, principals, keys bool) []string {
	out := ARMCapabilities(lane)
	if lane != "management" {
		return out
	}
	if principals {
		out = append(out, ARMPrincipalCapability)
	}
	if keys {
		out = append(out, ARMKeyCapability)
	}
	slices.Sort(out)
	return out
}
func validARMCapabilities(lane string, c []string) bool {
	if lane != "management" {
		return slices.Equal(c, ARMCapabilities(lane))
	}
	for _, p := range []bool{false, true} {
		for _, k := range []bool{false, true} {
			if slices.Equal(c, ARMFeatureCapabilities(lane, p, k)) {
				return true
			}
		}
	}
	return false
}
