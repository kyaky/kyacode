package harness

import (
	"os"
	"strconv"
	"strings"
)

// CodexHomeWiring is the subset of a persistent Codex home's config.toml
// that describes the gateway wiring: the provider base URL, the pinned
// model and the catalog path. `codex-desktop status` and `open` read it
// to catch a home whose gateway was rebuilt after the home was written.
type CodexHomeWiring struct {
	BaseURL string
	Model   string
	Catalog string
}

// ReadCodexHomeWiring parses the wiring keys out of a Codex home's
// config.toml. The writer owns the rendering (codexConfigToml), so this
// reader accepts that shape plus the equivalent key spellings TOML
// allows (quoted keys, dotted provider keys, CRLF, table comments).
// Unrelated tables and keys (the desktop app writes its own sections
// into the home) are ignored, and lines inside multiline strings are
// never read as structure.
func ReadCodexHomeWiring(configPath string) (CodexHomeWiring, error) {
	b, err := os.ReadFile(configPath)
	if err != nil {
		return CodexHomeWiring{}, err
	}
	var w CodexHomeWiring
	table := ""
	ml := ""
	for _, raw := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		if ml != "" {
			ml = tomlMultilineState(line, ml)
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if isCodexTableHeader(trimmed) {
			table = codexTableName(trimmed)
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if ok {
			nk := normalizeTomlKey(key)
			val := codexTOMLStringValue(strings.TrimSpace(value))
			switch {
			case table == "" && nk == "model":
				w.Model = val
			case table == "" && nk == "model_catalog_json":
				w.Catalog = val
			case table == "model_providers.kya" && nk == "base_url":
				w.BaseURL = val
			case (table == "" && nk == "model_providers.kya.base_url") ||
				(table == "model_providers" && nk == "kya.base_url"):
				w.BaseURL = val
			}
		}
		ml = tomlMultilineState(line, ml)
	}
	return w, nil
}

// codexConfigTomlMerged renders the managed wiring into the non-managed
// content of an existing config.toml: the desktop app and the editor
// write their own tables ([desktop], [plugins.*], [mcp_servers.*], ...)
// and root keys (model_reasoning_effort) into the home, so a rebuild
// replaces every managed key and the [model_providers.kya] table and
// keeps everything else verbatim. Existing TOML is scanned line-wise
// (multiline strings are tracked so their contents are never mistaken
// for structure; a root inline features table is rewritten as
// [features]).
func codexConfigTomlMerged(pairs []configPair, existing []byte) string {
	managedRoot := map[string]bool{}
	var managedRootLines, managedTableLines []string
	for _, p := range pairs {
		if name, ok := strings.CutPrefix(p.key, "model_providers.kya."); ok {
			managedTableLines = append(managedTableLines, name+" = "+p.value)
			continue
		}
		managedRoot[p.key] = true
		managedRootLines = append(managedRootLines, p.key+" = "+p.value)
	}
	keptRoot, keptTables := splitCodexConfigForMerge(existing, managedRoot)
	// A [features] table in the existing config cannot coexist with the
	// managed root dotted keys features.* (TOML forbids declaring the table
	// twice); when one is preserved, place the managed feature keys inside
	// it instead.
	var featureLines, remainingRoot []string
	for _, l := range managedRootLines {
		if strings.HasPrefix(l, "features.") {
			featureLines = append(featureLines, l)
		} else {
			remainingRoot = append(remainingRoot, l)
		}
	}
	for i := range keptTables {
		if codexTableName(keptTables[i][0]) != "features" {
			continue
		}
		for _, l := range featureLines {
			name, value, _ := strings.Cut(l, " = ")
			keptTables[i] = append(keptTables[i], strings.TrimPrefix(name, "features.")+" = "+value)
		}
		managedRootLines = remainingRoot
		break
	}
	var b strings.Builder
	writeLines := func(lines []string) {
		for _, l := range lines {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	writeLines(managedRootLines)
	writeLines(keptRoot)
	b.WriteString("\n[model_providers.kya]\n")
	writeLines(managedTableLines)
	for _, block := range keptTables {
		b.WriteString("\n")
		writeLines(block)
	}
	return b.String()
}

// splitCodexConfigForMerge returns the non-managed root lines and table
// blocks of an existing config.toml: managed root keys, the
// [model_providers.kya] table (including sub-tables) and the managed
// keys inside a [features] or [model_providers] parent table are
// dropped; everything else is preserved in order.
func splitCodexConfigForMerge(existing []byte, managedRoot map[string]bool) (root []string, tables [][]string) {
	if len(existing) == 0 {
		return nil, nil
	}
	lines := strings.Split(strings.ReplaceAll(string(existing), "\r\n", "\n"), "\n")
	current := -1 // -1 root, -2 dropping the managed provider table, >= 0 kept table
	currentTable := ""
	ml := ""
	appendCurrent := func(line string) {
		switch current {
		case -2:
			// the managed provider table is replaced wholesale
		case -1:
			root = append(root, line)
		default:
			tables[current] = append(tables[current], line)
		}
	}
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if ml != "" {
			appendCurrent(line)
			ml = tomlMultilineState(line, ml)
			continue
		}
		trimmed := strings.TrimSpace(line)
		if isCodexTableHeader(trimmed) {
			name := codexTableName(trimmed)
			if name == "model_providers.kya" || strings.HasPrefix(name, "model_providers.kya.") {
				current, currentTable = -2, name
				continue
			}
			tables = append(tables, []string{line})
			current, currentTable = len(tables)-1, name
			continue
		}
		switch current {
		case -2:
			ml = tomlMultilineState(line, ml)
		case -1:
			nk, ok := codexLineKey(line)
			if ok && (managedRoot[nk] || nk == "model_providers.kya" || strings.HasPrefix(nk, "model_providers.kya.")) {
				ml = tomlMultilineState(line, ml)
				continue
			}
			// A root inline features table cannot coexist with the managed
			// dotted features.* keys; carry its non-managed entries into a
			// [features] table that the merge fills with the managed keys.
			if ok && nk == "features" {
				if entries, parsed := parseCodexInlineTable(line); parsed {
					block := []string{"[features]"}
					for _, e := range entries {
						if e == "" {
							continue
						}
						ek, _, hasValue := strings.Cut(e, "=")
						if hasValue {
							k := normalizeTomlKey(ek)
							if k == "daemon_auto_start" || k == "plugins" {
								continue
							}
						}
						block = append(block, e)
					}
					tables = append(tables, block)
					ml = tomlMultilineState(line, ml)
					continue
				}
			}
			if trimmed != "" {
				root = append(root, line)
			}
			ml = tomlMultilineState(line, ml)
		default:
			nk, ok := codexLineKey(line)
			if ok {
				switch {
				case currentTable == "features" && (nk == "daemon_auto_start" || nk == "plugins"):
					ml = tomlMultilineState(line, ml)
					continue
				case currentTable == "model_providers" && (nk == "kya" || strings.HasPrefix(nk, "kya.")):
					ml = tomlMultilineState(line, ml)
					continue
				}
			}
			tables[current] = append(tables[current], line)
			ml = tomlMultilineState(line, ml)
		}
	}
	root = trimTrailingBlank(root)
	for i := range tables {
		tables[i] = trimTrailingBlank(tables[i])
	}
	return root, tables
}

func trimTrailingBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// isCodexTableHeader reports whether a trimmed line opens a TOML table
// or array-of-tables section: brackets close the header and only
// whitespace or a comment may follow.
func isCodexTableHeader(line string) bool {
	if !strings.HasPrefix(line, "[") {
		return false
	}
	var rest string
	if strings.HasPrefix(line, "[[") {
		i := strings.Index(line, "]]")
		if i < 0 {
			return false
		}
		rest = line[i+2:]
	} else {
		i := strings.IndexByte(line, ']')
		if i < 0 {
			return false
		}
		rest = line[i+1:]
	}
	rest = strings.TrimSpace(rest)
	return rest == "" || strings.HasPrefix(rest, "#")
}

// codexTableName normalizes a table header to its dotted path without
// whitespace or quote characters: [model_providers."kya"] and
// [ model_providers.kya ] both read as model_providers.kya.
func codexTableName(line string) string {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "[[") {
		s = strings.TrimPrefix(s, "[[")
		if i := strings.Index(s, "]]"); i >= 0 {
			s = s[:i]
		}
	} else {
		s = strings.TrimPrefix(s, "[")
		if i := strings.IndexByte(s, ']'); i >= 0 {
			s = s[:i]
		}
	}
	return normalizeTomlKey(s)
}

// normalizeTomlKey strips whitespace and quote characters from each
// dotted key or table segment: "model" and model both read as model.
func normalizeTomlKey(key string) string {
	parts := strings.Split(key, ".")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `"'`)
		parts[i] = p
	}
	return strings.Join(parts, ".")
}

// parseCodexInlineTable splits a single-line inline table value on its
// top-level commas, preserving nested tables/arrays and quoted commas.
func parseCodexInlineTable(line string) ([]string, bool) {
	_, value, ok := strings.Cut(strings.TrimSpace(line), "=")
	if !ok {
		return nil, false
	}
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "{") {
		return nil, false
	}
	close := strings.LastIndex(value, "}")
	if close < 0 {
		return nil, false
	}
	if tail := strings.TrimSpace(value[close+1:]); tail != "" && !strings.HasPrefix(tail, "#") {
		return nil, false
	}
	inner := strings.TrimSpace(value[1:close])
	if inner == "" {
		return nil, true
	}
	var entries []string
	depth := 0
	quote := byte(0)
	start := 0
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth == 0 {
				entries = append(entries, strings.TrimSpace(inner[start:i]))
				start = i + 1
			}
		}
	}
	entries = append(entries, strings.TrimSpace(inner[start:]))
	return entries, true
}

// codexLineKey extracts the normalized key of a TOML key = value line.
// Table headers and blank lines have no key.
func codexLineKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || isCodexTableHeader(trimmed) {
		return "", false
	}
	key, _, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", false
	}
	return normalizeTomlKey(key), true
}

// tomlMultilineState advances the multiline-string scanner over one
// line, returning the delimiter ("\"\"\"" or "”'") still open at the
// end of the line, or "" when no multiline string is open. Quoted
// single-line strings are skipped so their delimiters do not count.
func tomlMultilineState(line, state string) string {
	for i := 0; i < len(line); {
		switch state {
		case "":
			switch line[i] {
			case '"':
				if strings.HasPrefix(line[i:], `"""`) {
					state = `"""`
					i += 3
					continue
				}
				i++
				for i < len(line) {
					if line[i] == '\\' {
						i += 2
						continue
					}
					ch := line[i]
					i++
					if ch == '"' {
						break
					}
				}
			case '\'':
				if strings.HasPrefix(line[i:], `'''`) {
					state = `'''`
					i += 3
					continue
				}
				i++
				for i < len(line) {
					ch := line[i]
					i++
					if ch == '\'' {
						break
					}
				}
			default:
				i++
			}
		case `"""`:
			if line[i] == '\\' {
				i += 2
				continue
			}
			if strings.HasPrefix(line[i:], `"""`) {
				state = ""
				i += 3
				continue
			}
			i++
		default: // '''
			if strings.HasPrefix(line[i:], `'''`) {
				state = ""
				i += 3
				continue
			}
			i++
		}
	}
	return state
}

// codexTOMLStringValue decodes the leading TOML string literal in v (a
// double-quoted basic string or single-quoted literal string); any
// trailing comment is ignored.
func codexTOMLStringValue(v string) string {
	if strings.HasPrefix(v, `"`) {
		for i := 1; i < len(v); i++ {
			switch v[i] {
			case '\\':
				i++
			case '"':
				if s, err := strconv.Unquote(v[:i+1]); err == nil {
					return s
				}
				return v[1:i]
			}
		}
		return v
	}
	if strings.HasPrefix(v, "'") {
		for i := 1; i < len(v); i++ {
			if v[i] == '\'' {
				return v[1:i]
			}
		}
	}
	return v
}
