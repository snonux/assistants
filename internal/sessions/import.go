package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"git.buetow.org/assistants/internal/safefile"
)

// ImportPrefix preserves the original pi records (including tool calls,
// compactions and images). A branch copies only through the common entry.
func (s *Store) ImportPrefix(file, through string) ([]byte, string, error) {
	f, st, err := safefile.Open(s.root, file)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	if st.Size() > MaxFile {
		return nil, "", errors.New("session too large")
	}
	br := bufio.NewReader(f)
	var out bytes.Buffer
	parent := ""
	for first := true; ; first = false {
		line, err := readLine(br)
		if err != nil && err != io.EOF {
			return nil, "", err
		}
		if line == nil && err == nil {
			return nil, "", errors.New("oversized session record")
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var e raw
			if json.Unmarshal(line, &e) != nil || e.ID == "" || first && e.Type != "session" {
				return nil, "", errors.New("invalid session record")
			}
			if !first || through == "" {
				out.Write(bytes.TrimSpace(line))
				out.WriteByte('\n')
			}
			if !first {
				parent = e.ID
			}
			if through != "" && parent == through {
				return out.Bytes(), parent, nil
			}
		}
		if err == io.EOF {
			break
		}
	}
	if through != "" || out.Len() == 0 {
		return nil, "", ErrNotFound
	}
	return out.Bytes(), parent, nil
}
