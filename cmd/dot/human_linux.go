//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

// Quote fields that could inject a line or terminal control, or be mistaken
// for multiple fields. Ordinary names and paths stay easy to scan.
func humanField(s string) string {
	q := strconv.Quote(s)
	if len(q) != len(s)+2 || s == "" || strings.ContainsAny(s, " \t") {
		return q
	}
	return s
}

type humanWriter struct {
	out io.Writer
	err error
}

func (w *humanWriter) line(format string, args ...any) {
	if w.err != nil {
		return
	}
	text := fmt.Sprintf(format, args...) + "\n"
	n, err := io.WriteString(w.out, text)
	if err == nil && n != len(text) {
		err = io.ErrShortWrite
	}
	w.err = err
}

func (w *humanWriter) status(status, reason, hint string) {
	if reason != "" && reason != status {
		w.line("%s: %s", status, reason)
	} else {
		w.line("%s", status)
	}
	if hint != "" {
		w.line("%s", hint)
	}
}

func writeLocalHuman(out io.Writer, command, target, status string, data any, failure error, code int) int {
	w := humanWriter{out: out}
	if failure != nil {
		reason, hint := localDiagnostic(failure, status)
		w.status(status, reason, hint)
		if errors.Is(failure, workspace.ErrPublication) {
			var instance string
			switch r := data.(type) {
			case workspace.LocalInitResult:
				instance = r.Instance
			case map[string]string:
				instance = r["instance_id"]
			}
			if instance != "" {
				w.line("Repository instance: %s (use --confirm-instance to verify publication)", instance)
			}
		}
	} else {
		switch r := data.(type) {
		case workspace.LocalInitResult:
			switch command {
			case "init":
				w.line("Initialized Dot repository in %s", humanField(target))
			case "clone":
				w.line("Cloned %s (%d Strands)", humanField(target), r.Count)
			default:
				return 7
			}
		case workspace.CheckoutResult:
			if command != "add" || target == "" {
				return 7
			}
			if status == "ALREADY_MANAGED" {
				w.line("Already managed: %s", humanField(target))
			} else {
				w.line("Added: %s", humanField(target))
				if r.GitRules {
					w.line("GITIGNORE_NOT_APPLIED: %s", gitImportHint)
				}
			}
		default:
			return 7
		}
	}
	if w.err != nil {
		return 7
	}
	return code
}

func writeARMHuman(out, diag io.Writer, o armOptions, e armEnvelope, items []any, scope any, code int) int {
	w := humanWriter{out: out}
	if code != 0 {
		w.out = diag
		reason, _ := e.Reason.(string)
		outcome, _ := e.Outcome.(string)
		w.status(e.Status, reason, "")
		if outcome == "UNKNOWN" {
			w.line("The outcome is unknown. Check current state before repeating this request.")
		}
	} else {
		if repo, ok := scope.(*wire.CatalogRepository); ok && repo != nil {
			w.line("Repository: %s (%s, %s)", humanField(repo.Name), repo.RepositoryID, repo.Role)
		}
		if len(items) == 0 {
			switch o.command {
			case "repository catalog":
				w.line("No Strands.")
			case "admin namespace list":
				w.line("No namespaces.")
			case "admin repository list":
				w.line("No repositories.")
			case "admin principal list":
				w.line("No principals.")
			case "admin principal list-retired":
				w.line("No retired principals.")
			case "admin principal key list":
				w.line("No ordinary SSH keys.")
			case "admin authority list":
				w.line("No management SSH keys.")
			case "admin authority revoke", "admin principal key revoke":
				w.line("Key is not active.")
			default:
				w.line("No entries.")
			}
		}
		for _, item := range items {
			switch v := item.(type) {
			case *wire.ARMStatus:
				if v == nil {
					return 5
				}
				w.line("Connected to %s (%s; database %s)", humanField(o.remote), v.Lane, v.Database)
				w.line("Authority: %s (activation %s)", v.AuthorityID, v.ActivationID)
				w.line("Principal: %s", v.PrincipalID)
				w.line("Capabilities: %s", strings.Join(v.Capabilities, ", "))
			case wire.ARMItem:
				if v.RepositoryID != "" {
					action := ""
					if o.command == "admin repository create" {
						action = "Created repository: "
					}
					w.line("%s%s  %s  %s", action, humanField(v.Name), v.RepositoryID, v.Role)
					if v.Admin != "" {
						w.line("  Initial admin: %s", v.Admin)
					}
				} else {
					action := ""
					if o.command == "admin namespace create" {
						action = "Created namespace: "
					}
					w.line("%s%s  %s", action, humanField(v.Name), v.NamespaceID)
				}
			case wire.CatalogStrand:
				w.line("  %s  %s  revision %s (sequence %s)", humanField(v.Name), v.StrandID, v.RevisionID, v.Sequence)
				if o.features == wire.CatalogMetadataFeature && v.Commitment != "" {
					w.line("    commitment %s  committed %s", v.Commitment, v.CommittedAt)
					if v.Message != "" {
						w.line("    %s", humanField(v.Message))
					}
				}
			case wire.ARMPrincipal:
				if o.command == "admin principal retire" {
					w.line("Retired principal: %s", v.PrincipalID)
					continue
				}
				label := humanField(v.Name)
				if v.LabelOmitted {
					label = fmt.Sprintf("LABEL_OMITTED (%d bytes)", v.LabelBytes)
				}
				action := ""
				if o.command == "admin principal create" {
					action = "Created principal: "
				}
				w.line("%s%s  %s", action, label, v.PrincipalID)
			case wire.ARMKey:
				w.line("%s%s  %s  principal %s", humanKeyAction(o.command), v.Fingerprint, v.Algorithm, v.PrincipalID)
			case hostconfig.ManagementKey:
				w.line("%s%s  %s  principal %s  enrollment %s", humanKeyAction(o.command), v.Fingerprint, v.Algorithm, v.Principal, v.Enrollment)
			default:
				return 5
			}
		}
		if o.command == "admin principal list" || o.command == "admin principal list-retired" {
			if cursor, ok := scope.(map[string]string); ok && cursor["next_after"] != "" {
				w.line("NEXT_AFTER %s", cursor["next_after"])
			}
		}
	}
	if w.err != nil {
		return 5
	}
	return code
}

func humanKeyAction(command string) string {
	switch {
	case strings.HasSuffix(command, " key add") || strings.HasSuffix(command, " key_add"):
		return "Added key: "
	case strings.HasSuffix(command, " revoke") || strings.HasSuffix(command, " key_revoke"):
		return "Revoked key: "
	case strings.HasSuffix(command, " authority grant"):
		return "Granted management key: "
	}
	return ""
}

type checkedHumanWriter struct{ io.Writer }

func (w checkedHumanWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}
