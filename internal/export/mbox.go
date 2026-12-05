// Package export writes archived messages as MBOX, EML and ZIP files.
package export

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/BenGhosti/imap-sync/internal/store"
)

// WriteMBOX writes messages as an mboxrd-style stream. Missing archive files
// are skipped and counted.
func WriteMBOX(w io.Writer, messages []*store.Message) (written, skipped int, err error) {
	for _, m := range messages {
		raw, err := os.ReadFile(m.Path)
		if err != nil {
			skipped++
			continue
		}
		date := time.Now()
		if m.SentAt > 0 {
			date = time.Unix(m.SentAt, 0)
		}
		if _, err := fmt.Fprintf(w, "From %s %s\n", mboxFrom(m.FromAddr), date.Format("Mon Jan _2 15:04:05 2006")); err != nil {
			return written, skipped, err
		}
		raw = escapeFrom(raw)
		if _, err := w.Write(raw); err != nil {
			return written, skipped, err
		}
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			if _, err := io.WriteString(w, "\n"); err != nil {
				return written, skipped, err
			}
		}
		if _, err := io.WriteString(w, "\n"); err != nil {
			return written, skipped, err
		}
		written++
	}
	return written, skipped, nil
}

func mboxFrom(from string) string {
	from = strings.ReplaceAll(from, "\r", " ")
	from = strings.ReplaceAll(from, "\n", " ")
	from = strings.TrimSpace(from)
	if from == "" {
		return "MAILER-DAEMON"
	}
	if len(from) > 200 {
		from = from[:200]
	}
	return from
}

// escapeFrom applies mboxrd escaping so body lines beginning with "From "
// cannot be mistaken for message separators.
func escapeFrom(raw []byte) []byte {
	raw = bytes.ReplaceAll(raw, []byte("\nFrom "), []byte("\n>From "))
	if bytes.HasPrefix(raw, []byte("From ")) {
		raw = append([]byte(">"), raw...)
	}
	return raw
}
