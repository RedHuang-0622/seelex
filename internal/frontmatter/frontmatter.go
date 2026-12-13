// Package frontmatter parses optional YAML frontmatter from Markdown files.
package frontmatter

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"
)

const delimiter = "---"

var (
	crlf           = []byte("\r\n")
	lf             = []byte("\n")
	openDelimiter  = []byte(delimiter + "\n")
	closeDelimiter = []byte("\n" + delimiter + "\n")
)

// ParseBytes unmarshals YAML frontmatter into dst and returns the Markdown body
// as a byte slice without allocating an intermediate string for the full file.
// Files without frontmatter are returned unchanged.
func ParseBytes(data []byte, dst any) ([]byte, error) {
	normalized := data
	if bytes.Contains(data, crlf) {
		normalized = bytes.ReplaceAll(data, crlf, lf)
	}
	if !bytes.HasPrefix(normalized, openDelimiter) {
		return normalized, nil
	}

	rest := normalized[len(openDelimiter):]
	end := bytes.Index(rest, closeDelimiter)
	if end < 0 {
		return nil, fmt.Errorf("frontmatter: missing closing delimiter")
	}
	if dst != nil {
		if err := yaml.Unmarshal(rest[:end], dst); err != nil {
			return nil, fmt.Errorf("frontmatter: parse yaml: %w", err)
		}
	}
	return rest[end+len(closeDelimiter):], nil
}

// Parse unmarshals YAML frontmatter into dst and returns the Markdown body as
// an independent string that does not pin the full input buffer or frontmatter.
// Files without frontmatter are returned unchanged.
func Parse(data []byte, dst any) (string, error) {
	body, err := ParseBytes(data, dst)
	if err != nil {
		return "", err
	}
	if len(body) == 0 {
		return "", nil
	}
	return string(body), nil
}
