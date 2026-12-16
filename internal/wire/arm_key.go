package wire

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
)

type ARMKey struct {
	PrincipalID string `json:"principal_id"`
	Fingerprint string `json:"fingerprint"`
	Algorithm   string `json:"algorithm"`
}

func (q ARMRequest) Key() bool {
	switch q.Operation {
	case "arm_key_add", "arm_key_list", "arm_key_revoke":
		return true
	}
	return false
}

func decodeKeyFingerprint(s string) bool {
	const prefix = "SHA256:"
	if len(s) != len(prefix)+43 || s[:len(prefix)] != prefix {
		return false
	}
	d, e := base64.RawStdEncoding.Strict().DecodeString(s[len(prefix):])
	return e == nil && len(d) == 32 && base64.RawStdEncoding.EncodeToString(d) == s[len(prefix):]
}
func ARMKeyFingerprint(s string) string {
	if len(s) != 68 {
		return ""
	}
	d, e := base64.StdEncoding.Strict().DecodeString(s)
	if e != nil || len(d) != 51 || base64.StdEncoding.EncodeToString(d) != s || binary.BigEndian.Uint32(d[:4]) != 11 ||
		string(d[4:15]) != "ssh-ed25519" || binary.BigEndian.Uint32(d[15:19]) != 32 {
		return ""
	}
	digest := sha256.Sum256(d)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:])
}
func (q ARMRequest) validKey() bool {
	if q.Name != "" || q.Admin != "" || q.Limit != "" || q.After != "" || !uuid(q.TargetPrincipal) {
		return false
	}
	switch q.Operation {
	case "arm_key_add":
		return q.Fingerprint == "" && ARMKeyFingerprint(q.PublicKey) != ""
	case "arm_key_revoke":
		return q.PublicKey == "" && decodeKeyFingerprint(q.Fingerprint)
	case "arm_key_list":
		return q.PublicKey == "" && q.Fingerprint == ""
	}
	return false
}
func (q ARMRequest) ResultQuery() ARMRequest {
	if q.Operation == "arm_key_add" {
		q.Fingerprint = ARMKeyFingerprint(q.PublicKey)
		q.PublicKey = ""
	}
	return q
}
func (r ARMResult) validKeys(q ARMRequest) bool {
	if len(r.Items) != 0 || r.Remote != nil || r.PrincipalPage != nil || r.Keys == nil || len(*r.Keys) > MaxARMRows {
		return false
	}
	if q.Operation == "arm_key_add" && len(*r.Keys) != 1 || q.Operation == "arm_key_revoke" && len(*r.Keys) > 1 {
		return false
	}
	expected := q.ResultQuery().Fingerprint
	seen := map[string]bool{}
	for _, k := range *r.Keys {
		if k.PrincipalID != q.TargetPrincipal || k.Algorithm != "ssh-ed25519" || !decodeKeyFingerprint(k.Fingerprint) || seen[k.Fingerprint] ||
			expected != "" && k.Fingerprint != expected {
			return false
		}
		seen[k.Fingerprint] = true
	}
	return true
}
