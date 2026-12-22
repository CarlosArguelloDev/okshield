// Package summarizer implements deterministic, non-AI log normalization,
// structured JSON extraction, Drain-style template clustering and statistical
// container anomaly correlation for /whatsup and -pulse.
package summarizer

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Severity levels ordered by priority.
const (
	SevError = "ERROR"
	SevWarn  = "WARN"
	SevInfo  = "INFO"
)

const (
	maxDrainLeaves  = 32
	drainSimilarity = 0.6
)

// LogCluster represents a group of log lines sharing the same normalized template.
type LogCluster struct {
	Severity string `json:"severity"`
	Template string `json:"template"`
	Count    int    `json:"count"`
	Sample   string `json:"sample,omitempty"`
}

var builderPool = sync.Pool{
	New: func() any {
		var b strings.Builder
		b.Grow(256)
		return &b
	},
}

// NormalizeLine converts a raw log line (plain text or structured JSON) into
// its canonical template and extracts its severity (ERROR, WARN, INFO) without
// regular expressions on the hot path.
func NormalizeLine(line string) (severity, template string) {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
		if sev, tmpl, ok := normalizeJSONLine(trimmed); ok {
			return sev, tmpl
		}
	}

	severity = detectSeverity(trimmed)
	body := stripLeadingTimestamp(trimmed)

	b := builderPool.Get().(*strings.Builder)
	b.Reset()
	defer builderPool.Put(b)

	first := true
	seenBody := false
	for len(body) > 0 {
		i := 0
		for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
			i++
		}
		body = body[i:]
		if len(body) == 0 {
			break
		}
		j := 0
		for j < len(body) && body[j] != ' ' && body[j] != '\t' {
			j++
		}
		tok := body[:j]
		body = body[j:]

		if (!seenBody || isBracketedOrTaggedSev(tok)) && isSeverityToken(tok) {
			continue
		}
		seenBody = true
		if !first {
			b.WriteByte(' ')
		}
		first = false
		writeNormalizedToken(b, tok)
	}
	return severity, b.String()
}

func normalizeJSONLine(line string) (severity, template string, ok bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil || len(obj) == 0 {
		return "", "", false
	}

	var explicitSev, msgText, errText string
	extras := make([]string, 0, len(obj))

	for k, v := range obj {
		if isVolatileJSONKey(k) {
			continue
		}
		switch {
		case eqFold(k, "level") || eqFold(k, "lvl") || eqFold(k, "severity"):
			if s, isStr := v.(string); isStr {
				explicitSev = mapSeverityWord(s)
			}
		case eqFold(k, "msg") || eqFold(k, "message"):
			if s, isStr := v.(string); isStr {
				msgText = s
			} else if v != nil {
				msgText = fmt.Sprint(v)
			}
		case eqFold(k, "error") || eqFold(k, "err"):
			if s, isStr := v.(string); isStr && s != "" {
				errText = s
			} else if v != nil {
				errText = fmt.Sprint(v)
			}
		default:
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)

	b := builderPool.Get().(*strings.Builder)
	b.Reset()
	defer builderPool.Put(b)

	if msgText != "" {
		appendNormalizedText(b, msgText)
	}
	if errText != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("err=")
		appendNormalizedText(b, errText)
	}
	for _, k := range extras {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(normalizeJSONValue(obj[k]))
	}
	tmpl := b.String()
	if tmpl == "" {
		return "", "", false
	}

	sev := explicitSev
	if sev == "" {
		if errText != "" && !isBenignValue(errText) {
			sev = SevError
		} else if msgText != "" {
			sev = detectSeverity(msgText)
		} else {
			sev = SevInfo
		}
	}
	return sev, tmpl, true
}

func normalizeJSONValue(v any) string {
	switch val := v.(type) {
	case nil:
		return "<NIL>"
	case bool:
		if val {
			return "true"
		}
		return "false"
	case float64:
		return "<NUM>"
	case string:
		if val == "" {
			return `""`
		}
		return classifyAtom(val)
	case []any:
		return "<ARR>"
	case map[string]any:
		return "<OBJ>"
	default:
		return classifyAtom(fmt.Sprint(val))
	}
}

func isVolatileJSONKey(k string) bool {
	return eqFold(k, "ts") || eqFold(k, "time") || eqFold(k, "timestamp") ||
		eqFold(k, "@timestamp") || eqFold(k, "date") || eqFold(k, "t") ||
		eqFold(k, "caller") || eqFold(k, "request_id") || eqFold(k, "trace_id") ||
		eqFold(k, "span_id")
}

func appendNormalizedText(b *strings.Builder, body string) {
	first := b.Len() == 0
	for len(body) > 0 {
		i := 0
		for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
			i++
		}
		body = body[i:]
		if len(body) == 0 {
			break
		}
		j := 0
		for j < len(body) && body[j] != ' ' && body[j] != '\t' {
			j++
		}
		tok := body[:j]
		body = body[j:]
		if !first {
			b.WriteByte(' ')
		}
		first = false
		writeNormalizedToken(b, tok)
	}
}

// ClusterLogs groups raw log lines by normalized template using a lightweight
// Drain-style depth-2 index to merge single-parameter differences into <*>.
// Results are sorted by severity (ERROR > WARN > INFO), descending count, then
// template text.
func ClusterLogs(lines []string) []LogCluster {
	if len(lines) == 0 {
		return nil
	}
	type exactKey struct {
		sev  string
		tmpl string
	}
	type drainKey struct {
		sev   string
		nTok  int
		first string
	}
	type drainLeaf struct {
		pos    int
		tokens []string
	}

	idx := make(map[exactKey]int, min(len(lines), 64))
	buckets := make(map[drainKey][]drainLeaf, min(len(lines), 32))
	clusters := make([]LogCluster, 0, min(len(lines), 32))

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		sev, tmpl := NormalizeLine(line)
		if tmpl == "" {
			continue
		}
		ek := exactKey{sev: sev, tmpl: tmpl}
		if pos, ok := idx[ek]; ok {
			clusters[pos].Count++
			continue
		}

		toks := strings.Fields(tmpl)
		if len(toks) > 0 {
			first := toks[0]
			if isWildcardToken(first) {
				first = "<*>"
			}
			dk := drainKey{sev: sev, nTok: len(toks), first: first}
			leaves := buckets[dk]
			bestIdx := -1
			bestScore := 0.0
			for li := range leaves {
				score := tokenSimilarity(leaves[li].tokens, toks)
				if score >= drainSimilarity && score > bestScore {
					bestScore = score
					bestIdx = li
				}
			}
			if bestIdx >= 0 {
				leaf := &buckets[dk][bestIdx]
				oldTmpl := clusters[leaf.pos].Template
				changed := false
				for ti := range toks {
					if leaf.tokens[ti] != toks[ti] && leaf.tokens[ti] != "<*>" {
						leaf.tokens[ti] = "<*>"
						changed = true
					}
				}
				clusters[leaf.pos].Count++
				if changed {
					newTmpl := strings.Join(leaf.tokens, " ")
					delete(idx, exactKey{sev: sev, tmpl: oldTmpl})
					clusters[leaf.pos].Template = newTmpl
					idx[exactKey{sev: sev, tmpl: newTmpl}] = leaf.pos
				}
				idx[ek] = leaf.pos
				continue
			}

			pos := len(clusters)
			idx[ek] = pos
			clusters = append(clusters, LogCluster{
				Severity: sev,
				Template: tmpl,
				Count:    1,
				Sample:   line,
			})
			if len(leaves) < maxDrainLeaves {
				buckets[dk] = append(leaves, drainLeaf{pos: pos, tokens: toks})
			}
			continue
		}

		idx[ek] = len(clusters)
		clusters = append(clusters, LogCluster{
			Severity: sev,
			Template: tmpl,
			Count:    1,
			Sample:   line,
		})
	}

	sort.Slice(clusters, func(a, b int) bool {
		ra, rb := sevRank(clusters[a].Severity), sevRank(clusters[b].Severity)
		if ra != rb {
			return ra < rb
		}
		if clusters[a].Count != clusters[b].Count {
			return clusters[a].Count > clusters[b].Count
		}
		return clusters[a].Template < clusters[b].Template
	})
	return clusters
}

func tokenSimilarity(tmpl, cand []string) float64 {
	if len(tmpl) != len(cand) || len(tmpl) == 0 {
		return 0
	}
	matches := 0
	compared := 0
	literalMatch := 0
	for i := range tmpl {
		if tmpl[i] == "<*>" {
			continue
		}
		compared++
		if tmpl[i] == cand[i] {
			matches++
			if !isWildcardToken(tmpl[i]) {
				literalMatch++
			}
		}
	}
	if compared == 0 || literalMatch < 2 {
		return 0
	}
	return float64(matches) / float64(compared)
}

func isWildcardToken(s string) bool {
	return len(s) >= 3 && s[0] == '<' && s[len(s)-1] == '>'
}

func sevRank(s string) int {
	switch s {
	case SevError:
		return 0
	case SevWarn:
		return 1
	default:
		return 2
	}
}

// detectSeverity classifies log severity with zero heap allocations, avoiding
// false positives on benign key=value pairs (errors=0, timeout=30s) or URL paths
// (/api/errors).
func detectSeverity(line string) string {
	// Pass 1: explicit severity tokens (e.g. [ERROR], WARN, level=error).
	tokIdx := 0
	body := line
	var prevTok string
	for len(body) > 0 {
		i := 0
		for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
			i++
		}
		body = body[i:]
		if len(body) == 0 {
			break
		}
		j := 0
		for j < len(body) && body[j] != ' ' && body[j] != '\t' {
			j++
		}
		tok := body[:j]
		body = body[j:]

		if !eqFold(prevTok, "no") && prevTok != "0" && (tokIdx < 2 || isBracketedOrTaggedSev(tok)) {
			clean := trimSeverityPunct(tok)
			if sev := mapSeverityWord(clean); sev != "" {
				return sev
			}
		}
		if eq := strings.IndexByte(tok, '='); eq > 0 && eq < len(tok)-1 {
			k := trimSeverityPunct(tok[:eq])
			v := trimSeverityPunct(tok[eq+1:])
			if eqFold(k, "level") || eqFold(k, "lvl") || eqFold(k, "severity") {
				if sev := mapSeverityWord(v); sev != "" {
					return sev
				}
			}
		}

		prevTok = tok
		tokIdx++
	}

	// Pass 2: phrase and word-boundary heuristics ignoring negated/benign tokens.
	if hasNegatedErrorPhrase(line) {
		return SevInfo
	}
	if containsPhraseFold(line, "out of memory") ||
		containsPhraseFold(line, "connection refused") ||
		containsPhraseFold(line, "permission denied") ||
		containsPhraseFold(line, "timed out") ||
		containsPhraseFold(line, "deadline exceeded") ||
		containsPhraseFold(line, "timeout exceeded") ||
		containsPhraseFold(line, "request timeout") {
		return SevError
	}

	sawWarn := false
	body = line
	prevTok = ""
	for len(body) > 0 {
		i := 0
		for i < len(body) && (body[i] == ' ' || body[i] == '\t') {
			i++
		}
		body = body[i:]
		if len(body) == 0 {
			break
		}
		j := 0
		for j < len(body) && body[j] != ' ' && body[j] != '\t' {
			j++
		}
		tok := body[:j]
		body = body[j:]

		// Skip URL paths such as /api/errors or /retry.
		if strings.HasPrefix(tok, "/") && strings.Count(tok, "/") >= 1 {
			prevTok = tok
			continue
		}
		// Skip benign key=value parameters (errors=0, timeout=30s, slow_query_log=off).
		if eq := strings.IndexByte(tok, '='); eq > 0 && eq < len(tok)-1 {
			k := trimSeverityPunct(tok[:eq])
			v := trimSeverityPunct(tok[eq+1:])
			if isBenignValue(v) || eqFold(k, "timeout") || eqFold(k, "slow_query_log") || eqFold(k, "retry_budget") {
				prevTok = tok
				continue
			}
			if eqFold(k, "err") || eqFold(k, "error") {
				return SevError
			}
			prevTok = tok
			continue
		}

		// Skip "0 errors", "no error", "errors: 0".
		clean := trimSeverityPunct(tok)
		if eqFold(prevTok, "no") || prevTok == "0" {
			prevTok = tok
			continue
		}
		switch {
		case eqFold(clean, "error"), eqFold(clean, "errors"), eqFold(clean, "fatal"),
			eqFold(clean, "panic"), eqFold(clean, "crit"), eqFold(clean, "critical"),
			eqFold(clean, "oom"), eqFold(clean, "oomkilled"), eqFold(clean, "killed"),
			eqFold(clean, "refused"), eqFold(clean, "denied"), eqFold(clean, "exception"),
			eqFold(clean, "traceback"), eqFold(clean, "segfault"):
			if !strings.HasSuffix(tok, ":") || !strings.HasPrefix(body, " 0") {
				return SevError
			}
		case eqFold(clean, "timeout"):
			return SevError
		case eqFold(clean, "warn"), eqFold(clean, "warning"), eqFold(clean, "deprecated"),
			eqFold(clean, "retry"), eqFold(clean, "retrying"), eqFold(clean, "throttled"),
			eqFold(clean, "throttling"), eqFold(clean, "slow"):
			sawWarn = true
		}
		prevTok = tok
	}
	if sawWarn {
		return SevWarn
	}
	return SevInfo
}

func isBenignValue(v string) bool {
	return v == "" || v == "0" || eqFold(v, "false") || eqFold(v, "off") ||
		eqFold(v, "nil") || eqFold(v, "<nil>") || eqFold(v, "null") || eqFold(v, "none")
}

func hasNegatedErrorPhrase(line string) bool {
	return containsPhraseFold(line, "no error") && !containsPhraseFold(line, "fatal") && !containsPhraseFold(line, "panic")
}

func mapSeverityWord(clean string) string {
	switch {
	case eqFold(clean, "ERROR"), eqFold(clean, "ERR"), eqFold(clean, "FATAL"),
		eqFold(clean, "PANIC"), eqFold(clean, "CRIT"), eqFold(clean, "CRITICAL"):
		return SevError
	case eqFold(clean, "WARN"), eqFold(clean, "WARNING"):
		return SevWarn
	case eqFold(clean, "INFO"), eqFold(clean, "DEBUG"), eqFold(clean, "TRACE"):
		return ""
	default:
		return ""
	}
}

func trimSeverityPunct(s string) string {
	return strings.Trim(s, "[]():,\"'")
}

func isBracketedOrTaggedSev(tok string) bool {
	if len(tok) == 0 {
		return false
	}
	return tok[0] == '[' || tok[len(tok)-1] == ']' || tok[len(tok)-1] == ':' || tok[0] == '('
}

func isSeverityToken(tok string) bool {
	clean := trimSeverityPunct(tok)
	switch {
	case eqFold(clean, "INFO"), eqFold(clean, "WARN"), eqFold(clean, "WARNING"),
		eqFold(clean, "ERROR"), eqFold(clean, "ERR"), eqFold(clean, "FATAL"),
		eqFold(clean, "DEBUG"), eqFold(clean, "TRACE"):
		return true
	}
	return false
}

// stripLeadingTimestamp removes common log timestamp prefixes:
// ISO-8601/RFC3339, Go stdlib (YYYY/MM/DD HH:MM:SS), syslog (Oct 22 09:15:02),
// Nginx/Apache ([22/Oct/2026:09:15:02 +0000]), and Redis (1:M 22 Oct 2026 ...).
func stripLeadingTimestamp(s string) string {
	// ISO-8601 / RFC3339 or Go stdlib: 2026-10-22... or 2026/10/22...
	if len(s) >= 19 && isDigit(s[0]) && isDigit(s[1]) && isDigit(s[2]) && isDigit(s[3]) && (s[4] == '-' || s[4] == '/') {
		sp := strings.IndexByte(s, ' ')
		if sp > 0 {
			rest := strings.TrimLeft(s[sp+1:], " ")
			if len(rest) >= 8 && isDigit(rest[0]) && isDigit(rest[1]) && rest[2] == ':' {
				if sp2 := strings.IndexByte(rest, ' '); sp2 > 0 {
					return strings.TrimLeft(rest[sp2+1:], " ")
				}
			}
			return rest
		}
	}

	// Nginx / Apache CLF bracketed timestamp: [22/Oct/2026:09:15:02 +0000] ...
	if len(s) > 22 && s[0] == '[' && isDigit(s[1]) && isDigit(s[2]) && s[3] == '/' {
		if end := strings.IndexByte(s, ']'); end > 0 && end+1 < len(s) {
			return strings.TrimLeft(s[end+1:], " ")
		}
	}

	// Syslog: "Oct 22 09:15:02 ..." or "Oct  2 09:15:02 ..."
	if len(s) >= 16 && isMonthPrefix(s[:3]) && s[3] == ' ' {
		rest := strings.TrimLeft(s[4:], " ")
		sp := strings.IndexByte(rest, ' ')
		if sp > 0 && sp <= 2 && isAllDigits(rest[:sp]) {
			rest = strings.TrimLeft(rest[sp+1:], " ")
			if len(rest) >= 8 && isDigit(rest[0]) && isDigit(rest[1]) && rest[2] == ':' {
				if sp2 := strings.IndexByte(rest, ' '); sp2 > 0 {
					return strings.TrimLeft(rest[sp2+1:], " ")
				}
			}
		}
	}

	// Redis: "1:M 22 Oct 2026 09:15:02.123 * ..."
	if colon := strings.IndexByte(s, ':'); colon > 0 && colon <= 8 && isAllDigits(s[:colon]) && colon+2 < len(s) && s[colon+2] == ' ' {
		rest := s[colon+3:]
		if sp := strings.IndexByte(rest, ' '); sp > 0 && sp <= 2 && isAllDigits(rest[:sp]) {
			rest = rest[sp+1:]
			if len(rest) >= 4 && isMonthPrefix(rest[:3]) && rest[3] == ' ' {
				rest = rest[4:]
				if len(rest) >= 5 && isDigit(rest[0]) && isDigit(rest[1]) && isDigit(rest[2]) && isDigit(rest[3]) && rest[4] == ' ' {
					rest = rest[5:]
					if sp2 := strings.IndexByte(rest, ' '); sp2 > 0 {
						rest = strings.TrimLeft(rest[sp2+1:], " ")
						if len(rest) > 2 && (rest[0] == '*' || rest[0] == '#' || rest[0] == '-' || rest[0] == '.') && rest[1] == ' ' {
							return rest[2:]
						}
						return rest
					}
				}
			}
		}
	}

	return s
}

func isMonthPrefix(s string) bool {
	if len(s) != 3 {
		return false
	}
	switch {
	case eqFold(s, "Jan"), eqFold(s, "Feb"), eqFold(s, "Mar"), eqFold(s, "Apr"),
		eqFold(s, "May"), eqFold(s, "Jun"), eqFold(s, "Jul"), eqFold(s, "Aug"),
		eqFold(s, "Sep"), eqFold(s, "Oct"), eqFold(s, "Nov"), eqFold(s, "Dec"):
		return true
	}
	return false
}

func writeNormalizedToken(b *strings.Builder, tok string) {
	prefix, core, suffix := splitPunct(tok)
	if core == "" {
		b.WriteString(tok)
		return
	}
	b.WriteString(prefix)
	if eq := strings.IndexByte(core, '='); eq > 0 && eq < len(core)-1 {
		b.WriteString(core[:eq+1])
		b.WriteString(classifyAtom(core[eq+1:]))
	} else {
		b.WriteString(classifyAtom(core))
	}
	b.WriteString(suffix)
}

func classifyAtom(s string) string {
	// URLs
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return "<URL>"
	}
	// IPv4:Port or IPv4
	if ip, port, ok := strings.Cut(s, ":"); ok && isIPv4(ip) && isAllDigits(port) {
		return "<IP>:<PORT>"
	}
	if isIPv4(s) || isIPv6(s) {
		return "<IP>"
	}
	// UUID (8-4-4-4-12 hex)
	if isUUID(s) {
		return "<UUID>"
	}
	// Email address
	if isEmail(s) {
		return "<EMAIL>"
	}
	// Hex literal (0x... or >=8 hex chars with digits)
	if isHexToken(s) {
		return "<HEX>"
	}
	// File path containing at least two slashes
	if strings.HasPrefix(s, "/") && strings.Count(s, "/") >= 2 {
		return "<PATH>"
	}
	// Pure number or number with unit (e.g. 42, 123ms, 98.5%, 64MiB)
	if isNumberOrUnit(s) {
		return "<NUM>"
	}
	return s
}

func splitPunct(s string) (prefix, core, suffix string) {
	start := 0
	for start < len(s) && (s[start] == '[' || s[start] == '(' || s[start] == '"' || s[start] == '\'') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ']' || s[end-1] == ')' || s[end-1] == ',' || s[end-1] == ';' || s[end-1] == ':' || s[end-1] == '"' || s[end-1] == '\'') {
		end--
	}
	return s[:start], s[start:end], s[end:]
}

// isIPv4 validates dotted-quad IPv4 addresses without heap allocations.
func isIPv4(s string) bool {
	if len(s) < 7 || len(s) > 15 {
		return false
	}
	dots := 0
	octet := 0
	digits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '.' {
			if digits == 0 || dots == 3 {
				return false
			}
			dots++
			octet = 0
			digits = 0
			continue
		}
		if !isDigit(c) || digits == 3 {
			return false
		}
		octet = octet*10 + int(c-'0')
		if octet > 255 {
			return false
		}
		digits++
	}
	return dots == 3 && digits > 0
}

func isIPv6(s string) bool {
	if len(s) < 2 || len(s) > 45 {
		return false
	}
	colons := 0
	hasHex := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ':':
			colons++
		case isHexChar(c):
			hasHex = true
		case c == '.':
			// Allow IPv4-mapped IPv6 addresses like ::ffff:192.0.2.1
		default:
			return false
		}
	}
	return colons >= 2 && (hasHex || s == "::")
}

func isEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at >= len(s)-3 {
		return false
	}
	if strings.IndexByte(s[at+1:], '@') >= 0 {
		return false
	}
	domain := s[at+1:]
	dot := strings.LastIndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1
}

func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !isHexChar(s[i]) {
			return false
		}
	}
	return true
}

func isHexToken(s string) bool {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		if len(s) <= 2 {
			return false
		}
		for i := 2; i < len(s); i++ {
			if !isHexChar(s[i]) {
				return false
			}
		}
		return true
	}
	if len(s) < 8 {
		return false
	}
	hasDigit := false
	hasAlpha := false
	for i := 0; i < len(s); i++ {
		if !isHexChar(s[i]) {
			return false
		}
		if isDigit(s[i]) {
			hasDigit = true
		} else {
			hasAlpha = true
		}
	}
	return hasDigit && hasAlpha
}

func isNumberOrUnit(s string) bool {
	if len(s) == 0 || (!isDigit(s[0]) && (s[0] != '-' || len(s) == 1 || !isDigit(s[1]))) {
		return false
	}
	i := 0
	if s[0] == '-' {
		i++
	}
	for i < len(s) && (isDigit(s[i]) || s[i] == '.') {
		i++
	}
	rest := s[i:]
	switch rest {
	case "", "ms", "s", "us", "µs", "μs", "ns", "m", "h", "%", "B", "KB", "MB", "GB", "TB", "KiB", "MiB", "GiB", "TiB":
		return true
	}
	return false
}

func isAllDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isHexChar(b byte) bool {
	return isDigit(b) || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func eqFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if toLowerASCII(a[i]) != toLowerASCII(b[i]) {
			return false
		}
	}
	return true
}

func containsPhraseFold(s, phrase string) bool {
	if len(phrase) == 0 || len(s) < len(phrase) {
		return false
	}
	limit := len(s) - len(phrase)
	for i := 0; i <= limit; i++ {
		match := true
		for j := 0; j < len(phrase); j++ {
			if toLowerASCII(s[i+j]) != toLowerASCII(phrase[j]) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
