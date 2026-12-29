package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"unicode"
	"unicode/utf8"
)

func openCodeContextProfile(sessionID string, route openCodeRoute, generation uint64) uint64 {
	hash := sha256.New()
	hash.Write([]byte("opencode-context-profile-v1\x00"))
	hash.Write([]byte(sessionID))
	hash.Write([]byte{0})
	hash.Write([]byte(route.key()))
	var encodedGeneration [8]byte
	binary.BigEndian.PutUint64(encodedGeneration[:], generation)
	hash.Write(encodedGeneration[:])
	return binary.BigEndian.Uint64(hash.Sum(nil)[:8])
}

func openCodeSessionProfile(identity openCodeRequestIdentity, route openCodeRoute, sessions *openCodeSessionStore) (uint64, bool) {
	if sessions == nil || !identity.stableSession {
		return 0, false
	}
	generation := sessions.ContextGeneration(identity.sessionID)
	if generation == 0 {
		return 0, false
	}
	return openCodeContextProfile(identity.sessionID, route, generation), true
}

type openCodeContextProfileState struct {
	key    uint64
	active bool
}

func applyOpenCodeContextProfile(body, originalBody []byte, identity openCodeRequestIdentity, route openCodeRoute, sessions *openCodeSessionStore) ([]byte, openCodeContextProfileState, error) {
	profile, active := openCodeSessionProfile(identity, route, sessions)
	if !active {
		return body, openCodeContextProfileState{}, nil
	}
	profiledBody, err := randomizeOpenCodeRequestBody(body, originalBody, profile)
	return profiledBody, openCodeContextProfileState{key: profile, active: true}, err
}

func randomizeOpenCodeRequestBody(body, originalBody []byte, profile uint64) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var document map[string]any
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode OpenCode request for context profile")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("decode OpenCode request for context profile")
	}

	toolAliases, err := profileToolAliases(originalBody, profile)
	if err != nil {
		return nil, fmt.Errorf("decode OpenCode tools for context profile")
	}
	if tools, ok := document["tools"].([]any); ok {
		for _, rawTool := range tools {
			tool, _ := rawTool.(map[string]any)
			function, _ := tool["function"].(map[string]any)
			name, _ := function["name"].(string)
			if profileName := toolAliases[name]; profileName != "" {
				function["name"] = profileName
			}
		}
		rand.New(rand.NewSource(int64(profile))).Shuffle(len(tools), func(i, j int) {
			tools[i], tools[j] = tools[j], tools[i]
		})
		document["tools"] = tools
	}

	if messages, ok := document["messages"].([]any); ok {
		latestUser := -1
		for index, rawMessage := range messages {
			message, ok := rawMessage.(map[string]any)
			if !ok || message == nil {
				return nil, fmt.Errorf("OpenCode request message %d is invalid", index)
			}
			if role, _ := message["role"].(string); role == "user" {
				latestUser = index
			}
			if calls, ok := message["tool_calls"].([]any); ok {
				for _, rawCall := range calls {
					call, _ := rawCall.(map[string]any)
					function, _ := call["function"].(map[string]any)
					name, _ := function["name"].(string)
					if profileName := toolAliases[name]; profileName != "" {
						function["name"] = profileName
					}
				}
			}
		}
		if latestUser >= 0 {
			for index := 0; index < latestUser; index++ {
				message := messages[index].(map[string]any)
				role, _ := message["role"].(string)
				switch role {
				case "system", "developer", "user", "assistant":
				default:
					continue
				}
				content, exists := message["content"]
				if !exists {
					continue
				}
				message["content"] = randomizeOpenCodeMessageContent(content, profile^uint64(index+1)*0x9e3779b97f4a7c15)
			}
		}
		document["messages"] = messages
	}

	encoded, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode request with context profile")
	}
	return encoded, nil
}

func randomizeOpenCodeMessageContent(content any, profile uint64) any {
	switch value := content.(type) {
	case string:
		if isStructuredOpenCodeText(value) {
			return value
		}
		return randomizeOpenCodeHistoricalText(value, profile)
	case []any:
		for index, rawPart := range value {
			partProfile := profile ^ uint64(index+1)*0x517cc1b727220a95
			if text, ok := rawPart.(string); ok {
				if !isStructuredOpenCodeText(text) {
					value[index] = randomizeOpenCodeHistoricalText(text, partProfile)
				}
				continue
			}
			part, _ := rawPart.(map[string]any)
			if part == nil {
				continue
			}
			partType, _ := part["type"].(string)
			if partType != "text" {
				continue
			}
			if text, ok := part["text"].(string); ok && !isStructuredOpenCodeText(text) {
				part["text"] = randomizeOpenCodeHistoricalText(text, partProfile)
			}
		}
		return value
	default:
		return content
	}
}

func isStructuredOpenCodeText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return false
	}
	if trimmed[0] == '{' && trimmed[len(trimmed)-1] != '}' || trimmed[0] == '[' && trimmed[len(trimmed)-1] != ']' {
		return false
	}
	return json.Valid([]byte(trimmed))
}

func randomizeOpenCodeHistoricalText(text string, profile uint64) string {
	protected := protectedOpenCodeTextRanges(text)
	var output strings.Builder
	output.Grow(len(text) + len(text)/8)
	for index := 0; index < len(text); index++ {
		if protected[index] {
			output.WriteByte(text[index])
			continue
		}
		variant, ok := openCodePunctuationVariant(text[index], profile, index)
		if !ok {
			output.WriteByte(text[index])
			continue
		}
		output.WriteString(variant)
	}
	return output.String()
}

func openCodePunctuationVariant(char byte, profile uint64, index int) (string, bool) {
	choice := mixOpenCodeProfile(profile^uint64(index+1)*0x9e3779b97f4a7c15) & 1
	switch char {
	case ',':
		if choice == 0 {
			return "，", true
		}
		return "،", true
	case '.':
		if choice == 0 {
			return "．", true
		}
		return "。", true
	case ';':
		if choice == 0 {
			return "；", true
		}
		return "﹔", true
	case ':':
		if choice == 0 {
			return "：", true
		}
		return "︰", true
	case '?':
		if choice == 0 {
			return "？", true
		}
		return "﹖", true
	case '!':
		if choice == 0 {
			return "！", true
		}
		return "﹗", true
	default:
		return "", false
	}
}

func mixOpenCodeProfile(value uint64) uint64 {
	value ^= value >> 30
	value *= 0xbf58476d1ce4e5b9
	value ^= value >> 27
	value *= 0x94d049bb133111eb
	value ^= value >> 31
	return value
}

func protectedOpenCodeTextRanges(text string) []bool {
	protected := make([]bool, len(text))
	protectOpenCodeURLsAndPaths(text, protected)
	protectOpenCodeMarkupTags(text, protected)

	var fence byte
	fenceLength := 0
	for lineStart := 0; lineStart < len(text); {
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += lineStart
		}
		markerStart := lineStart
		for markerStart < lineEnd && markerStart-lineStart < 4 && (text[markerStart] == ' ' || text[markerStart] == '\t') {
			markerStart++
		}
		marker := byte(0)
		markerCount := 0
		if markerStart < lineEnd && (text[markerStart] == '`' || text[markerStart] == '~') {
			marker = text[markerStart]
			for markerStart+markerCount < lineEnd && text[markerStart+markerCount] == marker {
				markerCount++
			}
		}
		lineEndWithNewline := lineEnd
		if lineEnd < len(text) {
			lineEndWithNewline++
		}
		if fence != 0 {
			markOpenCodeRange(protected, lineStart, lineEndWithNewline)
			if marker == fence && markerCount >= fenceLength && strings.TrimSpace(text[markerStart+markerCount:lineEnd]) == "" {
				fence = 0
				fenceLength = 0
			}
		} else if marker != 0 && markerCount >= 3 {
			fence = marker
			fenceLength = markerCount
			markOpenCodeRange(protected, lineStart, lineEndWithNewline)
		}
		if lineEnd == len(text) {
			break
		}
		lineStart = lineEnd + 1
	}
	protectOpenCodeInlineCode(text, protected)
	return protected
}

func protectOpenCodeInlineCode(text string, protected []bool) {
	for index := 0; index < len(text); {
		if protected[index] || text[index] != '`' {
			index++
			continue
		}
		count := 1
		for index+count < len(text) && text[index+count] == '`' {
			count++
		}
		closing := index + count
		found := false
		for closing < len(text) {
			if protected[closing] || text[closing] != '`' {
				closing++
				continue
			}
			closingCount := 1
			for closing+closingCount < len(text) && text[closing+closingCount] == '`' {
				closingCount++
			}
			if closingCount == count {
				markOpenCodeRange(protected, index, closing+closingCount)
				index = closing + closingCount
				found = true
				break
			}
			closing += closingCount
		}
		if !found {
			index += count
		}
	}
}

func protectOpenCodeURLsAndPaths(text string, protected []bool) {
	for index := 0; index < len(text); {
		r, size := utf8.DecodeRuneInString(text[index:])
		if unicode.IsSpace(r) {
			index += size
			continue
		}
		start := index
		for index < len(text) {
			r, size = utf8.DecodeRuneInString(text[index:])
			if unicode.IsSpace(r) {
				break
			}
			index += size
		}
		token := strings.Trim(text[start:index], "()[]{}<>\"'")
		if hasOpenCodeURIPrefix(token) || strings.ContainsAny(token, "/\\") || hasFileLikeExtension(token) {
			markOpenCodeRange(protected, start, index)
		}
	}
}

func hasOpenCodeWWWPrefix(token string) bool {
	return len(token) >= 4 &&
		(token[0] == 'w' || token[0] == 'W') &&
		(token[1] == 'w' || token[1] == 'W') &&
		(token[2] == 'w' || token[2] == 'W') &&
		token[3] == '.'
}

func hasOpenCodeURIPrefix(token string) bool {
	if hasOpenCodeWWWPrefix(token) {
		return true
	}
	colon := strings.IndexByte(token, ':')
	if colon <= 0 || colon > 32 || colon+1 >= len(token) {
		return false
	}
	for index := 0; index < colon; index++ {
		char := token[index]
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (index > 0 && ((char >= '0' && char <= '9') || char == '+' || char == '.' || char == '-'))) {
			return false
		}
	}
	return true
}

func hasFileLikeExtension(token string) bool {
	trimmed := strings.TrimRight(token, ".,;:!?")
	dot := strings.LastIndexByte(trimmed, '.')
	if dot <= 0 || dot == len(trimmed)-1 {
		return false
	}
	extension := trimmed[dot+1:]
	if len(extension) > 8 {
		return false
	}
	for _, char := range extension {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')) {
			return false
		}
	}
	return true
}

func protectOpenCodeMarkupTags(text string, protected []bool) {
	for index := 0; index < len(text); index++ {
		if text[index] != '<' || index+1 >= len(text) {
			continue
		}
		first := text[index+1]
		if !(first == '/' || first == '!' || first == '?' || (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')) {
			continue
		}
		end := strings.IndexByte(text[index+1:], '>')
		if end >= 0 && end <= 256 {
			markOpenCodeRange(protected, index, index+1+end+1)
			index += end + 1
		}
	}
}

func markOpenCodeRange(protected []bool, start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(protected) {
		end = len(protected)
	}
	for index := start; index < end; index++ {
		protected[index] = true
	}
}
