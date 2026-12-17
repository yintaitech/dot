package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func isE6ENOSPC(mode string) bool {
	switch mode {
	case "e6-enospc-blocks-seed", "e6-enospc-inodes-seed", "e6-enospc-blocks-result", "e6-enospc-inodes-result":
		return true
	default:
		return false
	}
}

// Observe only genuine successful terminals from the disposable Authority.
// Seed drops the original ACK, retaining Pending. Result waits until the
// separate unprivileged writer has independently filled the bounded mount.
func e6ENOSPCTerminal(mode string, terminal []byte) error {
	var end struct {
		Operation string `json:"operation"`
		Status    string `json:"status"`
		Request   string `json:"request_id"`
	}
	want := "result"
	if strings.HasSuffix(mode, "-seed") {
		want = "commit"
	}
	if err := json.Unmarshal(terminal[5:], &end); err != nil || end.Operation != want || end.Status != "ACCEPTED" || end.Request == "" {
		return errors.New("expected the original genuine ACCEPTED terminal")
	}
	if err := evidence(mode, terminal[5:]); err != nil {
		return err
	}
	if want == "commit" {
		return nil // deliberate loss; no ACK returned to the caller
	}
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(filepath.Join(evidenceDir, mode+"-release")); err == nil {
			if _, err := os.Stdout.Write(terminal); err != nil {
				return err
			}
			return errDelivered
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("E6 ENOSPC supervisor release timed out")
}
