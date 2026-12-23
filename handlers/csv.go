package handlers

import "strings"

const (
	maxCSVUploadBytes = 10 << 20 // 10 MiB
	maxCSVRows        = 20000
)

// csvColumnMap maps CSV header names to column indexes.
type csvColumnMap map[string]int

// newCSVColumnMap builds the header->index map for an uploaded CSV file.
func newCSVColumnMap(header []string) csvColumnMap {
	m := make(csvColumnMap, len(header))
	for i, h := range header {
		h = strings.TrimPrefix(h, "\uFEFF")
		m[strings.TrimSpace(h)] = i
	}
	return m
}

// get returns the trimmed value of the named column in row ("" when absent).
func (m csvColumnMap) get(row []string, name string) string {
	if idx, ok := m[name]; ok && idx < len(row) {
		return strings.TrimSpace(row[idx])
	}
	return ""
}

// sanitizeCSVCell neutralizes spreadsheet formula injection in exported CSV cells.
func sanitizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
