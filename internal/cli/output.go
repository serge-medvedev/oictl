package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func (a *App) writeOutput(outPath string, body []byte) int {
	outPath = strings.TrimSpace(outPath)
	if outPath != "" {
		if err := writeSecureFile(outPath, body); err != nil {
			fmt.Fprintf(a.err, "write output: %v\n", err)
			return 1
		}
		return 0
	}
	if err := writeAll(a.out, body); err != nil {
		fmt.Fprintf(a.err, "write output: %v\n", err)
		return 1
	}
	return 0
}

func outputFormat(opts globalOptions, fallback string) string {
	return firstNonEmpty(opts.output, fallback)
}

func renderTableValue(decoded any) ([]byte, bool) {
	var rows []map[string]any
	switch value := decoded.(type) {
	case []any:
		if len(value) == 0 {
			return []byte("No results\n"), true
		}
		rows = make([]map[string]any, 0, len(value))
		for _, item := range value {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			rows = append(rows, row)
		}
	case map[string]any:
		rows = []map[string]any{value}
	default:
		return nil, false
	}
	columns := tableColumns(rows)
	if len(columns) == 0 {
		return nil, false
	}
	return formatTable(columns, rows), true
}

func formatTable(columns []string, rows []map[string]any) []byte {
	widths := make([]int, len(columns))
	for i, column := range columns {
		widths[i] = len(strings.ToUpper(column))
	}
	cells := make([][]string, len(rows))
	for r, row := range rows {
		line := make([]string, len(columns))
		for c, column := range columns {
			value := tableValue(row[column])
			line[c] = value
			if len(value) > widths[c] {
				widths[c] = len(value)
			}
		}
		cells[r] = line
	}
	var out bytes.Buffer
	for i, column := range columns {
		if i > 0 {
			out.WriteByte(' ')
		}
		fmt.Fprintf(&out, "%-*s", widths[i], strings.ToUpper(column))
	}
	out.WriteByte('\n')
	for _, line := range cells {
		for i, cell := range line {
			if i > 0 {
				out.WriteByte(' ')
			}
			fmt.Fprintf(&out, "%-*s", widths[i], cell)
		}
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func tableColumns(rows []map[string]any) []string {
	preferred := []string{"id", "chat_id", "model_id", "user_id", "name", "email", "title", "status", "count", "total", "total_tokens", "updated_at", "created_at"}
	seen := map[string]bool{}
	columns := make([]string, 0, 4)
	for _, column := range preferred {
		for _, row := range rows {
			if _, ok := row[column]; ok {
				columns = append(columns, column)
				seen[column] = true
				if len(columns) == 4 {
					return columns
				}
				break
			}
		}
	}
	keys := []string{}
	for _, row := range rows {
		for key := range row {
			if !seen[key] {
				keys = append(keys, key)
				seen[key] = true
			}
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		columns = append(columns, key)
		if len(columns) == 4 {
			break
		}
	}
	return columns
}

func tableValue(value any) string {
	var text string
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		text = typed
	case float64:
		if typed == float64(int64(typed)) {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprint(typed)
	default:
		body, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		text = string(body)
	}
	if len(text) > 48 {
		return text[:45] + "..."
	}
	return text
}
