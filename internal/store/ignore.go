package store

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/history"
)

type ignoreRule struct {
	parts     []string
	directory bool
}
type ignoreRules []ignoreRule

// DD-03 V1, exact bytes are preserved separately from parsed rules.
// Only a complete LF/CRLF line ending may consume a CR.
func parseIgnore(raw []byte) (ignoreRules, error) {
	if len(raw) > history.MaxRuleBytes {
		return nil, history.ErrLimit
	}
	if !utf8.Valid(raw) || bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		return nil, ErrInvalidInput
	}
	rules := ignoreRules{}
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if i < len(lines)-1 {
			line = strings.TrimSuffix(line, "\r")
		}
		for _, r := range line {
			if r < 32 || r == 127 {
				return nil, ErrInvalidInput
			}
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "!") || strings.ContainsAny(line, "\\[]") {
			return nil, ErrInvalidInput
		}
		directory := strings.HasSuffix(line, "/")
		if directory {
			line = strings.TrimSuffix(line, "/")
		}
		if len(line) > 1024 {
			return nil, ErrInvalidInput
		}
		parts := strings.Split(line, "/")
		if len(parts) > 32 {
			return nil, ErrInvalidInput
		}
		for _, p := range parts {
			if p == "" || p == "." || p == ".." || len(p) > 255 || p != "**" && strings.Contains(p, "**") {
				return nil, ErrInvalidInput
			}
		}
		rules = append(rules, ignoreRule{parts, directory})
		if len(rules) > 1024 {
			return nil, history.ErrLimit
		}
	}
	return rules, nil
}

// Greedy scalar wildcard match, bounded by component length. No recursion
// or regex backtracking; '?' consumes exactly one Unicode scalar.
func matchComponent(pattern, value string) bool {
	p, v := []rune(pattern), []rune(value)
	i, j, star, mark := 0, 0, -1, 0
	for j < len(v) {
		if i < len(p) && (p[i] == '?' || p[i] != '*' && p[i] == v[j]) {
			i++
			j++
			continue
		}
		if i < len(p) && p[i] == '*' {
			star = i
			i++
			mark = j
			continue
		}
		if star < 0 {
			return false
		}
		mark++
		j = mark
		i = star + 1
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}
func (rule ignoreRule) matches(parts []string) bool {
	// Dynamic programming on whole path components, including globstar.
	// Directory matches may end at any proper ancestor, never at the leaf.
	dp := make([]bool, len(parts)+1)
	dp[0] = true
	for _, p := range rule.parts {
		next := make([]bool, len(dp))
		if p == "**" {
			next[0] = dp[0]
			for j := 1; j < len(next); j++ {
				next[j] = dp[j] || next[j-1]
			}
		} else {
			for j := 1; j < len(next); j++ {
				next[j] = dp[j-1] && matchComponent(p, parts[j-1])
			}
		}
		dp = next
	}
	if !rule.directory {
		return dp[len(parts)]
	}
	for j := 1; j < len(parts); j++ {
		if dp[j] {
			return true
		}
	}
	return false
}
func (rules ignoreRules) excludes(path string) bool {
	if path == ".dotignore" {
		return false
	}
	parts := strings.Split(path, "/")
	for _, rule := range rules {
		if rule.matches(parts) {
			return true
		}
	}
	return false
}

// IgnoreMatcher exposes the same frozen grammar to the local scanner.
type IgnoreMatcher struct {
	rules ignoreRules
}

func ParseIgnore(raw []byte) (IgnoreMatcher, error) {
	rules, err := parseIgnore(raw)
	return IgnoreMatcher{rules: rules}, err
}

func (m IgnoreMatcher) ExcludesLeaf(path string) bool {
	return m.rules.excludes(path)
}

// A directory rule may match the directory itself or a proper ancestor.
// Append a synthetic leaf; non-directory rules are deliberately excluded.
func (m IgnoreMatcher) ExcludesDirectory(path string) bool {
	parts := strings.Split(path+"/x", "/")
	for _, rule := range m.rules {
		if rule.directory && rule.matches(parts) {
			return true
		}
	}
	return false
}
