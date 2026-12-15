package wire

import (
	"bufio"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LogPin and LogItem are the compact internal JSONL stream records. The
// first record is the pinned identity, including genesis for an empty log.
type LogPin struct {
	RevisionID string `json:"revision_id"`
	Sequence   string `json:"sequence"`
}

type LogItem struct {
	RevisionID       string `json:"revision_id"`
	Sequence         string `json:"sequence"`
	TransactionID    string `json:"transaction_id"`
	BaseRevisionID   string `json:"base_revision_id"`
	BaseSequence     string `json:"base_sequence"`
	OwnerPrincipalID string `json:"owner_principal_id"`
	RequestID        string `json:"request_id"`
}

// Human log may include one 4096-byte message, escaped as JSON.
const MaxLogLine = 32768

type HumanLogItem struct {
	LogItem
	Message string `json:"message"`
}

func readLogLine(r *bufio.Reader, limit int) ([]byte, error) {
	p, err := r.ReadSlice('\n')
	if err != nil || len(p) > limit || len(p) < 2 {
		return nil, ErrProtocol
	}
	return p[:len(p)-1], nil
}

// DecodeLogItems checks the staged verified stream independently of END.
// It returns only the observed pin and count; callers publish nothing until
// ReadLogEnd also succeeds. A complete stream must contain exactly min(pin
// sequence, limit) items with an unbroken descending identity chain.
func DecodeLogItems(r io.Reader, q LogRequest, spec StreamSpec) (LogCompletion, error) {
	if !q.valid() || spec.Kind != "log_items" || spec.Length > MaxSpool || !hexLower(spec.Digest, 64) {
		return LogCompletion{}, ErrProtocol
	}
	limit := 1024
	if q.Message {
		limit = MaxLogLine
	}
	b := bufio.NewReaderSize(r, limit)
	p, err := readLogLine(b, 1024)
	if err != nil {
		return LogCompletion{}, err
	}
	m, err := object(p, "revision_id", "sequence")
	if err != nil {
		return LogCompletion{}, err
	}
	pin, _ := stringValue(m["revision_id"])
	seq, ok := decimal(m["sequence"])
	if !uuid(pin) || !ok || seq > 100000 || (q.RevisionID != "" && pin != q.RevisionID) {
		return LogCompletion{}, ErrProtocol
	}
	count := seq
	if q.Limit != 0 {
		count = min(count, q.Limit)
	}
	next := pin
	seenRevs := make(map[string]bool)
	seenTx := make(map[string]bool)
	seenKeys := make(map[[2]string]bool)
	for i := uint64(0); i < count; i++ {
		p, err = readLogLine(b, limit)
		if err != nil {
			return LogCompletion{}, err
		}
		keys := []string{"revision_id", "sequence", "transaction_id", "base_revision_id", "base_sequence", "owner_principal_id", "request_id"}
		if q.Message {
			keys = append(keys, "message")
		}
		m, err = object(p, keys...)
		if err != nil {
			return LogCompletion{}, err
		}
		if q.Message {
			msg, ok := stringValue(m["message"])
			if !ok || len(msg) == 0 || len(msg) > 4096 || !utf8.ValidString(msg) || strings.ContainsRune(msg, 0) {
				return LogCompletion{}, ErrProtocol
			}
		}
		rid, _ := stringValue(m["revision_id"])
		tid, _ := stringValue(m["transaction_id"])
		base, _ := stringValue(m["base_revision_id"])
		owner, _ := stringValue(m["owner_principal_id"])
		req, _ := stringValue(m["request_id"])
		n, nok := decimal(m["sequence"])
		prev, pok := decimal(m["base_sequence"])
		key := [2]string{owner, req}
		if rid != next || !uuid(tid) || !uuid(base) || !uuid(owner) || !uuid(req) ||
			!nok || !pok || n != seq-i || prev != n-1 || seenRevs[rid] ||
			seenTx[tid] || seenKeys[key] || base == rid || seenRevs[base] {
			return LogCompletion{}, ErrProtocol
		}
		seenRevs[rid], seenTx[tid], seenKeys[key] = true, true, true
		next = base
	}
	if err = RequireEOF(b); err != nil {
		return LogCompletion{}, err
	}
	return LogCompletion{q.RepositoryID, q.StrandID, pin, count, spec}, nil
}

func EncodeLogPin(id string, seq uint64) ([]byte, error) {
	if !uuid(id) || seq > 100000 {
		return nil, ErrProtocol
	}
	return json.Marshal(LogPin{id, strconv.FormatUint(seq, 10)})
}

func EncodeLogItem(item LogItem) ([]byte, error) {
	return json.Marshal(item)
}
