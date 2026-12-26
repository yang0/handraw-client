package server

import (
	"encoding/json"
	"strings"
)

// stripThinkBlocks removes leaked reasoning blocks (<think>...</think>) that some
// OpenAI-compatible relays include inside message.content before JSON output (#401).
func stripThinkBlocks(s string) string {
	out := s
	for {
		low := strings.ToLower(out)
		start := strings.Index(low, "<think>")
		if start < 0 {
			break
		}
		endRel := strings.Index(low[start+7:], "</think>")
		if endRel < 0 {
			// Unclosed <think> block: if a JSON object starts after it, keep from '{'.
			if brace := strings.IndexByte(out[start:], '{'); brace >= 0 {
				out = out[:start] + out[start+brace:]
			} else {
				out = out[:start]
			}
			break
		}
		end := start + 7 + endRel + len("</think>")
		out = out[:start] + out[end:]
	}
	return out
}

// stripMarkdownCodeFences removes outer ```json ... ``` wrappers without destroying
// interior string contents.
func stripMarkdownCodeFences(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") {
		return t
	}
	if nl := strings.IndexByte(t, '\n'); nl >= 0 {
		t = t[nl+1:]
	} else {
		t = strings.TrimPrefix(t, "```")
	}
	t = strings.TrimSpace(t)
	if strings.HasSuffix(t, "```") {
		t = strings.TrimSpace(strings.TrimSuffix(t, "```"))
	}
	return t
}

// extractBalancedJSON locates the first JSON object or array using string- and escape-aware
// bracket balancing. It returns (candidate, true) when a complete balanced top-level JSON
// value is found, or (partialFromOpeningBracket, false) when truncated (#401).
func extractBalancedJSON(raw string) (string, bool) {
	cleaned := stripMarkdownCodeFences(stripThinkBlocks(raw))
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", false
	}

	objIdx := strings.IndexByte(cleaned, '{')
	arrIdx := strings.IndexByte(cleaned, '[')
	start := -1
	if objIdx >= 0 && (arrIdx < 0 || objIdx < arrIdx) {
		start = objIdx
	} else if arrIdx >= 0 {
		start = arrIdx
	}
	if start < 0 {
		return cleaned, false
	}

	var stack []byte
	inStr := false
	escaped := false
	for i := start; i < len(cleaned); i++ {
		ch := cleaned[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) > 0 && stack[len(stack)-1] == ch {
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return cleaned[start : i+1], true
				}
			}
		}
	}
	return cleaned[start:], false
}

// isTruncatedJSONText reports whether a JSONMode response was cut short by token limit
// or returned an unclosed top-level JSON structure (#401).
func isTruncatedJSONText(raw, finishReason string) bool {
	fr := strings.ToLower(strings.TrimSpace(finishReason))
	cand, complete := extractBalancedJSON(raw)
	if fr == "length" || fr == "max_tokens" || fr == "max_output_tokens" {
		if !complete || !json.Valid([]byte(cand)) {
			return true
		}
	}
	if cand == "" {
		return false
	}
	if (cand[0] == '{' || cand[0] == '[') && !complete {
		return true
	}
	return false
}

// stitchContinuedJSON seamlessly joins a truncated JSON prefix with an LLM continuation
// chunk, deduplicating accidental boundary overlap and handling full-restart replies (#401).
func stitchContinuedJSON(prev, chunk string) string {
	cleanPrev := strings.TrimRight(stripMarkdownCodeFences(stripThinkBlocks(prev)), "\r\n")
	cleanChunk := stripThinkBlocks(chunk)
	trimmedChunk := strings.TrimSpace(cleanChunk)
	if strings.HasPrefix(trimmedChunk, "```") {
		cleanChunk = stripMarkdownCodeFences(trimmedChunk)
		trimmedChunk = strings.TrimSpace(cleanChunk)
	}
	if trimmedChunk == "" {
		return cleanPrev
	}
	// If the model ignored "continue" and returned a brand-new complete JSON object, prefer it!
	if (strings.HasPrefix(trimmedChunk, "{") || strings.HasPrefix(trimmedChunk, "[")) && json.Valid([]byte(trimmedChunk)) {
		return trimmedChunk
	}
	// Trim leading newlines/spaces only when prev ended outside a string or with whitespace.
	cont := strings.TrimLeft(cleanChunk, "\r\n")
	// Deduplicate short boundary overlap (e.g. model repeating the last 1..48 bytes of prev).
	maxOverlap := len(cleanPrev)
	if len(cont) < maxOverlap {
		maxOverlap = len(cont)
	}
	if maxOverlap > 64 {
		maxOverlap = 64
	}
	overlap := 0
	for n := maxOverlap; n >= 3; n-- {
		if strings.HasSuffix(cleanPrev, cont[:n]) {
			overlap = n
			break
		}
	}
	return cleanPrev + cont[overlap:]
}

func isHexDigitByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func nextNonWSIdx(s string, idx int) int {
	for idx < len(s) && (s[idx] == ' ' || s[idx] == '\t' || s[idx] == '\r' || s[idx] == '\n') {
		idx++
	}
	return idx
}

func isJSONValueStarter(b byte) bool {
	return b == '"' || b == '{' || b == '[' || b == '-' || (b >= '0' && b <= '9') || b == 't' || b == 'f' || b == 'n'
}

// sanitizeJSONSyntax repairs common universal LLM JSON defects (raw newlines/tabs in strings,
// invalid backslash escapes, unescaped interior quotes in string values, trailing commas before } or ]) (#401, #933).
func sanitizeJSONSyntax(s string) string {
	// Pass 1: escape raw control characters, invalid escapes, and unescaped interior quotes inside string literals.
	var b strings.Builder
	b.Grow(len(s) + 32)
	var containerStack []byte
	inStr := false
	strIsKey := false
	expectKey := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !inStr {
			switch ch {
			case '{':
				containerStack = append(containerStack, '{')
				expectKey = true
			case '[':
				containerStack = append(containerStack, '[')
				expectKey = false
			case '}':
				if len(containerStack) > 0 && containerStack[len(containerStack)-1] == '{' {
					containerStack = containerStack[:len(containerStack)-1]
				}
				expectKey = false
			case ']':
				if len(containerStack) > 0 && containerStack[len(containerStack)-1] == '[' {
					containerStack = containerStack[:len(containerStack)-1]
				}
				expectKey = false
			case ',':
				expectKey = len(containerStack) > 0 && containerStack[len(containerStack)-1] == '{'
			case ':':
				expectKey = false
			case '"':
				inStr = true
				strIsKey = expectKey
				expectKey = false
			}
			b.WriteByte(ch)
			continue
		}
		if escaped {
			escaped = false
			b.WriteByte(ch)
			continue
		}
		if ch == '\\' {
			if i+1 >= len(s) {
				b.WriteString(`\\`)
				continue
			}
			nxt := s[i+1]
			validEsc := nxt == '"' || nxt == '\\' || nxt == '/' || nxt == 'b' || nxt == 'f' || nxt == 'n' || nxt == 'r' || nxt == 't'
			if nxt == 'u' && i+5 < len(s) &&
				isHexDigitByte(s[i+2]) && isHexDigitByte(s[i+3]) && isHexDigitByte(s[i+4]) && isHexDigitByte(s[i+5]) {
				validEsc = true
			}
			if validEsc {
				escaped = true
				b.WriteByte(ch)
			} else {
				// Invalid JSON escape (e.g. \~, \', \-, Windows path C:\Users): double-escape the backslash (#933).
				b.WriteString(`\\`)
			}
			continue
		}
		switch ch {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '"':
			// Check whether this quote genuinely terminates the JSON string or is an unescaped
			// interior quote (e.g. "标题出现"免费领", 属于营销号" or "他喊道"快跑"").
			j := nextNonWSIdx(s, i+1)
			closes := false
			if j >= len(s) {
				closes = true
			} else {
				top := byte(0)
				if len(containerStack) > 0 {
					top = containerStack[len(containerStack)-1]
				}
				switch s[j] {
				case ':':
					// Only an object key string may close before ':'.
					closes = strIsKey
				case ',':
					if !strIsKey {
						k := nextNonWSIdx(s, j+1)
						if k >= len(s) {
							closes = true
						} else if top == '{' {
							closes = s[k] == '"' || s[k] == '}'
						} else if top == '[' {
							closes = isJSONValueStarter(s[k]) || s[k] == ']'
						} else {
							closes = isJSONValueStarter(s[k]) || s[k] == '}' || s[k] == ']'
						}
					}
				case '}':
					if !strIsKey && (top == '{' || top == 0) {
						k := nextNonWSIdx(s, j+1)
						closes = k >= len(s) || s[k] == ',' || s[k] == '}' || s[k] == ']'
					}
				case ']':
					if !strIsKey && (top == '[' || top == 0) {
						k := nextNonWSIdx(s, j+1)
						closes = k >= len(s) || s[k] == ',' || s[k] == '}' || s[k] == ']'
					}
				}
			}
			if closes {
				inStr = false
				strIsKey = false
				b.WriteByte('"')
			} else {
				b.WriteString(`\"`)
			}
		default:
			if ch < 0x20 {
				continue
			}
			b.WriteByte(ch)
		}
	}
	pass1 := b.String()

	// Pass 2: strip trailing commas right before '}' or ']' outside string literals.
	var out strings.Builder
	out.Grow(len(pass1))
	inStr = false
	escaped = false
	for i := 0; i < len(pass1); i++ {
		ch := pass1[i]
		if inStr {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			out.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inStr = true
			out.WriteByte(ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(pass1) && (pass1[j] == ' ' || pass1[j] == '\t' || pass1[j] == '\r' || pass1[j] == '\n') {
				j++
			}
			if j < len(pass1) && (pass1[j] == '}' || pass1[j] == ']') {
				continue
			}
		}
		out.WriteByte(ch)
	}
	return out.String()
}

// closeTruncatedJSON attempts to cleanly close an incomplete JSON object/array by trimming
// dangling incomplete trailing keys/colons/commas and emitting missing closing brackets (#401).
func closeTruncatedJSON(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return t
	}
	// Strip a trailing incomplete escape sequence if the cut happened right after '\'.
	if strings.HasSuffix(t, `\`) {
		t = strings.TrimSuffix(t, `\`)
	}

	var stack []byte
	inStr := false
	escaped := false
	lastSafeCut := 0
	for i := 0; i < len(t); i++ {
		ch := t[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) > 0 && stack[len(stack)-1] == ch {
				stack = stack[:len(stack)-1]
				lastSafeCut = i + 1
			}
		case ',':
			lastSafeCut = i
		}
	}

	tryClose := func(base string) (string, bool) {
		trimmed := strings.TrimRight(base, " \t\r\n,:")
		if trimmed == "" {
			return "", false
		}
		// Recompute bracket stack & string state on trimmed base.
		var st []byte
		inS := false
		esc := false
		for i := 0; i < len(trimmed); i++ {
			ch := trimmed[i]
			if inS {
				if esc {
					esc = false
				} else if ch == '\\' {
					esc = true
				} else if ch == '"' {
					inS = false
				}
				continue
			}
			switch ch {
			case '"':
				inS = true
			case '{':
				st = append(st, '}')
			case '[':
				st = append(st, ']')
			case '}', ']':
				if len(st) > 0 && st[len(st)-1] == ch {
					st = st[:len(st)-1]
				}
			}
		}
		var sb strings.Builder
		sb.WriteString(trimmed)
		if inS {
			if strings.HasSuffix(trimmed, `\`) {
				// Avoid escaping the closing quote.
				s2 := strings.TrimSuffix(trimmed, `\`)
				sb.Reset()
				sb.WriteString(s2)
			}
			sb.WriteByte('"')
		}
		for i := len(st) - 1; i >= 0; i-- {
			sb.WriteByte(st[i])
		}
		cand := sanitizeJSONSyntax(sb.String())
		if json.Valid([]byte(cand)) {
			return cand, true
		}
		return cand, false
	}

	// First try closing directly (works when cut inside a string value or after a complete value).
	if closed, ok := tryClose(t); ok {
		return closed
	}
	// Fallback: cut back to the last comma or completed nested value (drops a half-written key like `,"pac`).
	if lastSafeCut > 1 && lastSafeCut < len(t) {
		if closed, ok := tryClose(t[:lastSafeCut]); ok {
			return closed
		}
	}
	return t
}

// extractAndRepairJSON is the universal structured-JSON extraction and syntax-sanitization
// pipeline shared across all LLM JSON endpoints (#401).
// It repairs complete-but-quirky JSON (<think> tags, code fences, raw newlines/tabs in strings,
// unescaped interior quotes, trailing commas) WITHOUT silently closing truncated partial JSON,
// so genuine truncations trigger multi-turn continuation, retry, or safe complete-item salvage.
func extractAndRepairJSON(raw string) (string, bool) {
	cand, complete := extractBalancedJSON(raw)
	if cand == "" {
		return "", false
	}
	if complete && json.Valid([]byte(cand)) {
		return cand, true
	}
	sanitized := sanitizeJSONSyntax(cand)
	if complete && json.Valid([]byte(sanitized)) {
		return sanitized, true
	}
	// Re-run balanced extraction after syntax sanitization (e.g. unescaped interior quotes can
	// confuse the first balance pass before sanitization fixes them!).
	if bal2, ok2 := extractBalancedJSON(sanitized); ok2 && json.Valid([]byte(bal2)) {
		return bal2, true
	}
	// Full-body sanitization fallback: if an unescaped interior quote contained '}' or ']',
	// the initial extractBalancedJSON(raw) may have stopped early; sanitize the full cleaned
	// payload from its opening bracket and re-extract (#933).
	cleanedFull := strings.TrimSpace(stripMarkdownCodeFences(stripThinkBlocks(raw)))
	objIdx := strings.IndexByte(cleanedFull, '{')
	arrIdx := strings.IndexByte(cleanedFull, '[')
	start := -1
	if objIdx >= 0 && (arrIdx < 0 || objIdx < arrIdx) {
		start = objIdx
	} else if arrIdx >= 0 {
		start = arrIdx
	}
	if start >= 0 {
		sanFull := sanitizeJSONSyntax(cleanedFull[start:])
		if bal3, ok3 := extractBalancedJSON(sanFull); ok3 && json.Valid([]byte(bal3)) {
			return bal3, true
		}
	}
	return cand, false
}

// formatJSONDiagnosticSnippet returns a concise diagnostic showing total rune length,
// finishReason, and both head and tail snippets so truncation is immediately obvious (#401).
func formatJSONDiagnosticSnippet(raw, finishReason string) string {
	rs := []rune(strings.TrimSpace(raw))
	n := len(rs)
	var parts []string
	parts = append(parts, "长度="+strings.TrimSpace(stringFromInt(n)))
	if fr := strings.TrimSpace(finishReason); fr != "" {
		parts = append(parts, "finishReason="+fr)
	}
	if n <= 120 {
		parts = append(parts, "响应："+string(rs))
	} else {
		parts = append(parts, "开头："+string(rs[:55])+"… 结尾：…"+string(rs[n-55:]))
	}
	return strings.Join(parts, "｜")
}

func stringFromInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
