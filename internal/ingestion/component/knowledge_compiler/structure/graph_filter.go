package structure

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// scalarString renders a scalar payload value the way Python str() does for
// the types JSON and tests use; maps/slices render as "".
func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// allowedTypeCodes mirrors _struct_allowed_type_codes: English type codes
// declared on the template. An empty set means "do not filter".
func allowedTypeCodes(parserConfig map[string]any, kind string) map[string]bool {
	sectionKey := "relation"
	outputKey := "relations"
	if kind == "entity" {
		sectionKey = "entity"
		outputKey = "entities"
	}
	section := configSection(parserConfig, sectionKey, "EntitySpecification", "entity_specification", "entitySpecification")
	if kind != "entity" {
		section = configSection(parserConfig, sectionKey, "RelationSpecification", "relation_specification", "relationSpecification")
	}
	if section == nil {
		output := commonGetMap(parserConfig, "output")
		section = commonGetMap(output, outputKey)
	}
	codes := map[string]bool{}
	for _, raw := range configFields(section) {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		code := strings.TrimSpace(scalarString(field["type"]))
		if code != "" {
			codes[strings.ToLower(code)] = true
		}
	}
	return codes
}

// commonGetMap keeps the filter logic callable on nil configs without importing
// the common package in every helper signature.
func commonGetMap(cfg map[string]any, key string) map[string]any {
	if cfg == nil {
		return nil
	}
	if m, ok := cfg[key].(map[string]any); ok {
		return m
	}
	for k, v := range cfg {
		if strings.EqualFold(k, key) {
			if m, ok := v.(map[string]any); ok {
				return m
			}
		}
	}
	return nil
}

func cleanCitedIDs(raw any, chunkTexts map[string]string) []string {
	ids, ok := raw.([]string)
	if s, isString := raw.(string); isString {
		ids = []string{s}
		ok = true
	}
	if !ok {
		switch x := raw.(type) {
		case []any:
			ids = make([]string, 0, len(x))
			for _, item := range x {
				ids = append(ids, scalarString(item))
			}
		default:
			return nil
		}
	}
	selected := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, chunkID := range ids {
		chunkID = strings.TrimSpace(chunkID)
		if _, exists := chunkTexts[chunkID]; exists && !seen[chunkID] {
			seen[chunkID] = true
			selected = append(selected, chunkID)
		}
	}
	return selected
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(text, "\n")
}

func truncateRunes(s string, limit int) string {
	if limit < 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= limit {
		return s
	}
	return string(rs[:limit])
}

// truncateNameAtBoundary cuts an over-long clause name at the last punctuation
// boundary within the limit instead of a hard rune cut, so split pieces never
// end mid-token (e.g. "（SL252-20" or "在对应水位772."). A candidate is only
// accepted when its brackets and quotes are balanced and the trimmed result
// keeps at least minCleanRunes runes; otherwise it returns "" so the caller
// can drop the piece instead of emitting a mangled name.
func truncateNameAtBoundary(name string, limit int) string {
	if utf8.RuneCountInString(name) <= limit {
		return name
	}
	runes := []rune(name)
	if limit <= 0 {
		return ""
	}
	candidate := runes[:limit]
	closing := map[rune]bool{
		'》': true, '）': true, '】': true, '」': true, '』': true, '”': true,
		'，': true, '。': true, '；': true, '、': true,
	}
	const minCleanRunes = 6
	for i := len(candidate) - 1; i >= 0; i-- {
		if !closing[candidate[i]] {
			continue
		}
		seg := candidate[:i+1]
		if !bracketsBalanced(seg) || i+1 < minCleanRunes {
			continue
		}
		trimmed := strings.TrimRight(string(seg), "，。、；")
		if utf8.RuneCountInString(trimmed) < minCleanRunes {
			continue
		}
		return trimmed
	}
	return ""
}

// bracketsBalanced reports whether every bracket and quote opener in seg has
// its closer later in seg.
func bracketsBalanced(seg []rune) bool {
	openers := map[rune]rune{'《': '》', '（': '）', '【': '】', '「': '」', '『': '』', '“': '”'}
	var stack []rune
	for _, r := range seg {
		if _, isOpener := openers[r]; isOpener {
			stack = append(stack, r)
			continue
		}
		if opener, isCloser := reverseOpener(r); isCloser {
			if len(stack) == 0 || stack[len(stack)-1] != opener {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	return len(stack) == 0
}

func reverseOpener(closer rune) (rune, bool) {
	switch closer {
	case '》':
		return '《', true
	case '）':
		return '（', true
	case '】':
		return '【', true
	case '」':
		return '「', true
	case '』':
		return '『', true
	case '”':
		return '“', true
	}
	return 0, false
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

func isHeadingNumeral(r rune) bool {
	return isASCIIDigit(r) || strings.ContainsRune("一二三四五六七八九十", r)
}

func isHeadingRoman(r rune) bool {
	return r == 'I' || r == 'V' || r == 'X' || strings.ContainsRune("ⅠⅡⅢⅣⅤⅥⅦⅧⅨⅩ", r)
}

// stripHeadingPrefix mirrors Python _HEADING_PREFIX_RE, hand-written because
// RE2 lacks the negative lookahead in the numbering alternative.
func stripHeadingPrefix(line string) string {
	rs := []rune(line)
	consumeSpace := func(i int) int {
		for i < len(rs) && unicode.IsSpace(rs[i]) {
			i++
		}
		return i
	}
	// A: 第?numeral+[、.．](?![0-9])\s*
	{
		i := 0
		if i < len(rs) && rs[i] == '第' {
			i++
		}
		start := i
		for i < len(rs) && isHeadingNumeral(rs[i]) {
			i++
		}
		if i > start && i < len(rs) && (rs[i] == '、' || rs[i] == '.' || rs[i] == '．') && !(i+1 < len(rs) && isASCIIDigit(rs[i+1])) {
			i++
			i = consumeSpace(i)
			return string(rs[i:])
		}
	}
	// B: [（(]numeral+[）)]\s*
	{
		i := 0
		if i < len(rs) && (rs[i] == '（' || rs[i] == '(') {
			i++
			start := i
			for i < len(rs) && isHeadingNumeral(rs[i]) {
				i++
			}
			if i > start && i < len(rs) && (rs[i] == '）' || rs[i] == ')') {
				i++
				i = consumeSpace(i)
				return string(rs[i:])
			}
		}
	}
	// C: [0-9]+(?:\.[0-9]+)*[、.．]?\s*
	{
		i := 0
		start := i
		for i < len(rs) && isASCIIDigit(rs[i]) {
			i++
		}
		if i > start {
			for i+1 < len(rs) && rs[i] == '.' && isASCIIDigit(rs[i+1]) {
				i += 2
				for i < len(rs) && isASCIIDigit(rs[i]) {
					i++
				}
			}
			if i < len(rs) && (rs[i] == '、' || rs[i] == '.' || rs[i] == '．') {
				i++
			}
			i = consumeSpace(i)
			return string(rs[i:])
		}
	}
	// D: [IVXⅠⅡⅢⅣⅤⅥⅦⅧⅨⅩ]+[、.．]\s*
	{
		i := 0
		start := i
		for i < len(rs) && isHeadingRoman(rs[i]) {
			i++
		}
		if i > start && i < len(rs) && (rs[i] == '、' || rs[i] == '.' || rs[i] == '．') {
			i++
			i = consumeSpace(i)
			return string(rs[i:])
		}
	}
	return line
}

func headingLine(line string) string {
	cleaned := strings.TrimSpace(line)
	if cleaned == "" || utf8.RuneCountInString(cleaned) > 40 {
		return ""
	}
	return strings.Trim(stripHeadingPrefix(cleaned), " ：:.")
}

func headingHit(text string, names []string) string {
	for _, rawLine := range splitLines(text) {
		line := strings.TrimSpace(rawLine)
		if line == "" || utf8.RuneCountInString(line) > 40 {
			continue
		}
		cleaned := strings.Trim(stripHeadingPrefix(line), " ：:.")
		if cleaned == "" {
			continue
		}
		cleanedNorm := normMention(cleaned)
		for _, name := range names {
			if cleanedNorm == normMention(name) {
				return name
			}
		}
	}
	return ""
}

// splitSentences mirrors re.split(r"(?<=[。！？；\n.!?;])", text): each piece
// keeps its trailing delimiter. An ASCII dot between two digits is a decimal
// point or date separator, not a sentence boundary.
func splitSentences(text string) []string {
	if text == "" {
		return nil
	}
	runes := []rune(text)
	var parts []string
	var b strings.Builder
	for i, r := range runes {
		b.WriteRune(r)
		switch r {
		case '。', '！', '？', '；', '\n', '.', '!', '?', ';':
			if r == '.' && i > 0 && i+1 < len(runes) && isASCIIDigit(runes[i-1]) && isASCIIDigit(runes[i+1]) {
				continue
			}
			parts = append(parts, b.String())
			b.Reset()
		}
	}
	if b.Len() > 0 {
		parts = append(parts, b.String())
	}
	return parts
}

// alternativeJoinedEndpoints reports whether a precedes edge merely joins two
// alternatives with 或 in the cited text ("直至低洞闸门全开或溢洪道闸门全部开启")
// — an either/or branch, not an ordered step — and must not be kept as a
// sequence claim. Only the text strictly between the two endpoint mentions is
// inspected, so an 或 inside either endpoint's own name does not count.
func alternativeJoinedEndpoints(from, to, cited string) bool {
	text := normMention(cited)
	if text == "" {
		return false
	}
	fromNorm, toNorm := normMention(from), normMention(to)
	if fromNorm == "" || toNorm == "" {
		return false
	}
	fromIdx := strings.Index(text, fromNorm)
	toIdx := strings.Index(text, toNorm)
	if fromIdx < 0 || toIdx < 0 {
		return false
	}
	var between string
	if fromIdx < toIdx {
		between = text[fromIdx+len(fromNorm) : toIdx]
	} else {
		between = text[toIdx+len(toNorm) : fromIdx]
	}
	return strings.Contains(between, "或")
}

func evidenceSentences(text, left, right string, limit int) []string {
	if limit <= 0 {
		limit = 3
	}
	var hits []string
	for _, part := range splitSentences(text) {
		snippet := strings.TrimSpace(part)
		if snippet == "" {
			continue
		}
		if !(mentionInText(left, snippet) && mentionInText(right, snippet)) {
			continue
		}
		if utf8.RuneCountInString(snippet) > 480 {
			pos := -1
			if trimmed := strings.TrimSpace(left); trimmed != "" {
				if idx := strings.Index(snippet, trimmed); idx >= 0 {
					pos = utf8.RuneCountInString(snippet[:idx])
				}
			}
			if pos < 0 {
				pos = 0
			}
			rs := []rune(snippet)
			start := pos - 80
			if start < 0 {
				start = 0
			}
			end := start + 480
			if end > len(rs) {
				end = len(rs)
			}
			snippet = strings.TrimSpace(string(rs[start:end]))
		}
		if !containsString(hits, snippet) {
			hits = append(hits, snippet)
		}
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

func evidenceSentencesAny(text string, leftNames, rightNames []string, mask []string, limit int) []string {
	if limit <= 0 {
		limit = 3
	}
	var hits []string
	for _, part := range splitSentences(text) {
		snippet := strings.TrimSpace(part)
		if snippet == "" {
			continue
		}
		if !(mentionAny(leftNames, snippet, mask...) && mentionAny(rightNames, snippet, mask...)) {
			continue
		}
		if utf8.RuneCountInString(snippet) > 480 {
			anchor := ""
			for _, name := range leftNames {
				if mentionInText(name, snippet) {
					anchor = name
					break
				}
			}
			pos := 0
			if anchor != "" {
				if idx := strings.Index(snippet, anchor); idx >= 0 {
					pos = utf8.RuneCountInString(snippet[:idx])
				} else {
					pos = -1
				}
			}
			rs := []rune(snippet)
			start := pos - 80
			if start < 0 {
				start = 0
			}
			end := start + 480
			if end > len(rs) {
				end = len(rs)
			}
			snippet = strings.TrimSpace(string(rs[start:end]))
		}
		if snippet != "" && !containsString(hits, snippet) {
			hits = append(hits, snippet)
		}
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

func passageWindow(text string, leftNames, rightNames []string, limit int) string {
	if limit <= 0 {
		limit = 800
	}
	if !(mentionAny(leftNames, text, rightNames...) && mentionAny(rightNames, text, leftNames...)) {
		return ""
	}
	var positions []int
	for _, name := range append(append([]string{}, leftNames...), rightNames...) {
		needle := strings.TrimSpace(name)
		if utf8.RuneCountInString(needle) < 2 {
			continue
		}
		if idx := strings.Index(text, needle); idx >= 0 {
			positions = append(positions, utf8.RuneCountInString(text[:idx]))
		}
	}
	rs := []rune(text)
	if len(positions) == 0 {
		if len(rs) > limit {
			rs = rs[:limit]
		}
		return strings.TrimSpace(string(rs))
	}
	minPos := positions[0]
	for _, p := range positions[1:] {
		if p < minPos {
			minPos = p
		}
	}
	start := minPos - 80
	if start < 0 {
		start = 0
	}
	if start > len(rs) {
		start = len(rs)
	}
	end := start + limit
	if end > len(rs) {
		end = len(rs)
	}
	return strings.TrimSpace(string(rs[start:end]))
}

func headingPartEvidence(text string, leftNames, rightNames []string) string {
	leftHeading := headingHit(text, leftNames)
	rightHeading := headingHit(text, rightNames)
	if (leftHeading != "") == (rightHeading != "") {
		return ""
	}
	headingNames := leftNames
	otherNames := rightNames
	if rightHeading != "" {
		headingNames = rightNames
		otherNames = leftNames
	}
	if !mentionAny(otherNames, text, headingNames...) {
		return ""
	}
	heading := leftHeading
	if heading == "" {
		heading = rightHeading
	}
	headingNorm := normMention(heading)
	for _, rawLine := range splitLines(text) {
		line := strings.TrimSpace(rawLine)
		if line != "" && mentionAny(otherNames, line, headingNames...) && !strings.Contains(normMention(line), headingNorm) {
			return truncateRunes(heading+"\n"+line, 480)
		}
	}
	return heading
}

func payloadTypeCode(payload map[string]any, allowed map[string]bool) string {
	raw := strings.TrimSpace(scalarString(payload["type"]))
	if raw == "" || len(allowed) == 0 {
		return raw
	}
	folded := strings.ToLower(raw)
	if !allowed[folded] {
		return ""
	}
	return folded
}

func endpointText(payload map[string]any, fields []string) string {
	for _, field := range fields {
		value, exists := payload[field]
		if !exists || value == nil {
			continue
		}
		text := strings.TrimSpace(scalarString(value))
		if text != "" && !isInvalidSentinel(text) {
			return text
		}
	}
	return ""
}

// response_stage regime helpers ------------------------------------------------

var extrinsicInstrumentMarkers = []string{"按照", "依据", "根据", "遵照", "执行", "适用", "参照", "见《", "见＜"}
var instrumentNouns = []string{"预案", "规程", "计划", "方案", "导则", "标准", "规定", "办法", "细则"}

var stageEventTailRe = regexp.MustCompile(`([ⅠⅡⅢⅣIV]{1,3}|[1-4])级\s*应急响应\s*事件`)

func responseStageRegime(entityType, name, citedTextValue string) string {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	name = strings.TrimSpace(name)
	if entityType != "response_stage" || name == "" {
		return ""
	}
	text := citedTextValue
	if text == "" {
		text = name
	}
	key, _ := alignmentIdentity(entityType, name, text)
	switch {
	case strings.HasPrefix(key, "response_stage:抢险:"):
		return "flood_rescue"
	case strings.HasPrefix(key, "response_stage:大坝响应:"):
		return "dam_emergency"
	case strings.HasPrefix(key, "response_stage:大坝预警:"):
		return "dam_warning"
	case strings.HasPrefix(key, "response_stage:防御:"):
		return "flood_defense"
	case strings.HasPrefix(key, "response_stage:泄流:"):
		return "release_phase"
	}
	if strings.Contains(name, "抢险") {
		return "flood_rescue"
	}
	if strings.Contains(name, "应急响应") && !strings.Contains(name, "抢险") {
		return "dam_emergency"
	}
	for _, color := range stageColors {
		if strings.Contains(name, color) && strings.Contains(name, "预警") {
			return "dam_warning"
		}
	}
	if strings.Contains(name, "防御") && !strings.Contains(name, "标准") && !strings.Contains(name, "重点") {
		return "flood_defense"
	}
	if citedTextValue != "" {
		if (strings.Contains(citedTextValue, "应急抢险") && !strings.Contains(citedTextValue, "大坝安全") && strings.Contains(name, "抢险")) ||
			(strings.Contains(name, "响应") && strings.Contains(citedTextValue, "抢险")) {
			return "flood_rescue"
		}
		if strings.Contains(citedTextValue, "大坝安全") && !strings.Contains(citedTextValue, "应急抢险") && strings.Contains(name, "应急响应") {
			return "dam_emergency"
		}
	}
	return "generic"
}

var stageResponseRe = regexp.MustCompile(`[ⅠⅡⅢⅣIV1-4]级应急响应`)
var stageRescueResponseRe = regexp.MustCompile(`[ⅠⅡⅢⅣIV1-4]级应急抢险响应`)

func inferLocalStageRegimes(chunkTexts map[string]string) map[string]int {
	counts := map[string]int{}
	for _, text := range sortedChunkTexts(chunkTexts) {
		if strings.TrimSpace(text) == "" {
			continue
		}
		if strings.Contains(text, "级应急抢险响应") || strings.Contains(text, "级应急抢险") {
			counts["flood_rescue"] += strings.Count(text, "级应急抢险响应") + strings.Count(text, "级应急抢险")
		}
		counts["dam_emergency"] += len(stageResponseRe.FindAllString(text, -1)) - len(stageRescueResponseRe.FindAllString(text, -1))
		for _, color := range stageColors {
			if strings.Contains(text, color+"预警") || strings.Contains(text, "级"+color+"预警") {
				counts["dam_warning"]++
			}
		}
		if strings.Contains(text, "级防御") && !strings.Contains(text, "防御标准") {
			counts["flood_defense"] += strings.Count(text, "级防御")
		}
	}
	return counts
}

func documentPrimaryRegimes(chunkTexts map[string]string) map[string]bool {
	counts := inferLocalStageRegimes(chunkTexts)
	if len(counts) == 0 {
		return map[string]bool{}
	}
	type entry struct {
		key   string
		count int
	}
	ranked := make([]entry, 0, len(counts))
	for k, v := range counts {
		ranked = append(ranked, entry{k, v})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].count != ranked[j].count {
			return ranked[i].count > ranked[j].count
		}
		return ranked[i].key < ranked[j].key
	})
	primary := map[string]bool{ranked[0].key: true}
	if len(ranked) > 1 {
		threshold := ranked[0].count / 4
		if threshold < 3 {
			threshold = 3
		}
		if ranked[1].count >= threshold {
			primary[ranked[1].key] = true
		}
	}
	return primary
}

func findRuneSubslice(hay []rune, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(hay) {
		return -1
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		match := true
		for j := range needle {
			if hay[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func containsAnyString(haystack string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func isExtrinsicStageMention(text, stageName string) bool {
	if text == "" || stageName == "" {
		return false
	}
	norm := normMention(text)
	stageNorm := normMention(stageName)
	if stageNorm == "" || !strings.Contains(norm, stageNorm) {
		return false
	}
	if stageEventTailRe.MatchString(strings.ReplaceAll(text, " ", "")) {
		return true
	}
	normRunes := []rune(norm)
	stageRunes := []rune(stageNorm)
	idx := findRuneSubslice(normRunes, stageRunes)
	if idx < 0 {
		return false
	}
	windowStart := idx - 160
	if windowStart < 0 {
		windowStart = 0
	}
	windowEnd := idx + len(stageRunes) + 32
	if windowEnd > len(normRunes) {
		windowEnd = len(normRunes)
	}
	window := string(normRunes[windowStart:windowEnd])
	afterStart := idx + len(stageRunes)
	afterEnd := afterStart + 16
	if afterEnd > len(normRunes) {
		afterEnd = len(normRunes)
	}
	after := ""
	if afterStart < len(normRunes) {
		after = string(normRunes[afterStart:afterEnd])
	}
	hasStageResponse := strings.Contains(stageNorm, "应急响应")
	noRescue := !strings.Contains(stageNorm, "抢险")
	if strings.Contains(after, "事件") {
		if containsAnyString(window, extrinsicInstrumentMarkers) {
			return true
		}
		if containsAnyString(window, instrumentNouns) && hasStageResponse && noRescue {
			return true
		}
	}
	if containsAnyString(window, extrinsicInstrumentMarkers) && containsAnyString(window, instrumentNouns) {
		if hasStageResponse && noRescue {
			return true
		}
	}
	return false
}

func shouldDropResponseStage(item map[string]any, chunkTexts map[string]string, nameField string) bool {
	entityType := strings.ToLower(strings.TrimSpace(scalarString(item["type"])))
	name := strings.TrimSpace(scalarString(item[nameField]))
	if entityType != "response_stage" || name == "" {
		return false
	}
	citedTextValue := citedText(item, chunkTexts)
	regime := responseStageRegime(entityType, name, citedTextValue)
	if regime == "" || regime == "generic" {
		return false
	}
	for _, cid := range rawChunkIDList(item["source_chunk_ids"]) {
		if isExtrinsicStageMention(chunkTexts[strings.TrimSpace(cid)], name) {
			return true
		}
	}
	if isExtrinsicStageMention(citedTextValue, name) {
		return true
	}
	primary := documentPrimaryRegimes(chunkTexts)
	if len(primary) == 0 {
		return false
	}
	if primary[regime] {
		return false
	}
	if regime == "dam_emergency" && primary["flood_rescue"] {
		return true
	}
	if regime == "flood_rescue" && primary["dam_emergency"] && !primary["flood_rescue"] {
		return true
	}
	if regime == "dam_warning" && !primary["dam_warning"] {
		return true
	}
	return false
}

func anchorEntityCitations(item map[string]any, chunkTexts map[string]string, nameField string) []string {
	cited := cleanCitedIDs(item["source_chunk_ids"], chunkTexts)
	if len(cited) > 0 {
		needles := entityCitationNeedles(item, nameField)
		supported := make([]string, 0, len(cited))
		for _, chunkID := range cited {
			text := chunkTexts[chunkID]
			for _, needle := range needles {
				if mentionInText(needle, text) {
					supported = append(supported, chunkID)
					break
				}
			}
		}
		if len(supported) > 0 {
			return supported
		}
		// None of the model-cited chunks support the entity: discard them all
		// instead of appending inferred chunks to the unsupported set.
		cited = nil
	}
	for _, chunkID := range inferEntityCitedChunks(item, chunkTexts, nameField) {
		if !containsString(cited, chunkID) {
			cited = append(cited, chunkID)
		}
	}
	return cited
}

func entityCitationNeedles(item map[string]any, nameField string) []string {
	entityType := strings.ToLower(strings.TrimSpace(stringOf(item["type"])))
	name := strings.TrimSpace(stringOf(item[nameField]))
	var needles []string
	if name != "" {
		needles = append(needles, name)
	}
	for _, alias := range rawAliases(item["aliases"]) {
		if text := strings.TrimSpace(alias); text != "" {
			needles = append(needles, text)
		}
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		if canonical := strings.TrimSpace(row.canonical); canonical != "" {
			needles = append(needles, canonical)
		}
		for _, form := range row.forms {
			if text := strings.TrimSpace(form); text != "" {
				needles = append(needles, text)
			}
		}
	}
	return needles
}

func assignGraphName(item map[string]any, nameField, name string) {
	if item == nil {
		return
	}
	item[nameField] = name
	item["name"] = name
}

// cleanGraphEntityName fixes deterministic OCR/extraction artifacts in entity
// names. Person names drop OCR-inserted spaces so the same name extracted from
// different chunks (e.g. "田 荣" vs "田荣") canonicalizes to one entity.
func cleanGraphEntityName(name, entityType string) string {
	text := strings.TrimSpace(name)
	if text == "" {
		return text
	}
	if strings.ToLower(strings.TrimSpace(entityType)) == "person" {
		var b strings.Builder
		b.Grow(len(text))
		for _, r := range text {
			if unicode.IsSpace(r) {
				continue
			}
			b.WriteRune(r)
		}
		text = b.String()
	}
	text = strings.ReplaceAll(text, "上上报", "上报")
	return strings.TrimSpace(text)
}

// shouldSuppressGraphEntityName rejects constraint/measure names that are
// whole sentences, conditional clauses, or long comma/enumeration listings.
// The source wording still lives in the entity description; keeping it out of
// the name prevents duplicate sentence-sized entities.
func shouldSuppressGraphEntityName(entityType, name string) bool {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	if entityType != "constraint" && entityType != "measure" {
		return false
	}
	text := strings.TrimSpace(name)
	if text == "" {
		return false
	}
	if utf8.RuneCountInString(text) > 30 {
		return true
	}
	if strings.ContainsAny(text, "。；;\n") {
		return true
	}
	if strings.HasSuffix(text, "、") || strings.HasSuffix(text, "，") || strings.HasSuffix(text, ",") {
		return true
	}
	if strings.Contains(text, "时") {
		if strings.HasPrefix(text, "当") || strings.HasPrefix(text, "若") || strings.HasPrefix(text, "如果") {
			return true
		}
		for _, tail := range []string{"时启动", "时立即", "时应", "时由", "时采取", "时将", "时通知", "时组织", "时进行"} {
			if strings.Contains(text, tail) {
				return true
			}
		}
	}
	if strings.Count(text, "、") >= 2 && utf8.RuneCountInString(text) >= 18 {
		return true
	}
	return false
}

func addGraphRename(rename map[string][]string, from string, to []string) {
	from = strings.TrimSpace(from)
	if from == "" || len(to) == 0 {
		return
	}
	if len(to) == 1 && strings.TrimSpace(to[0]) == from {
		return
	}
	rename[from] = to
}

// prepareGraphItems mirrors _struct_prepare_graph_items: retype duty stations,
// clean deterministic name noise, suppress sentence-sized constraint/measure
// names, and split merged flood-limit / semicolon startup-condition constraints.
func prepareGraphItems(items, relations []map[string]any, parserConfig map[string]any, chunkTexts map[string]string) ([]map[string]any, []map[string]any) {
	entityCodes := allowedTypeCodes(parserConfig, "entity")
	nameField := EntityIDField(parserConfig)
	prepared := make([]map[string]any, 0, len(items))
	rename := map[string][]string{}
	taken := map[string]bool{}
	for _, item := range items {
		if item != nil {
			taken[normMention(scalarString(item[nameField]))] = true
		}
	}
	batchText := strings.Join(sortedChunkTexts(chunkTexts), "\n")
	for _, item := range items {
		if item == nil {
			prepared = append(prepared, item)
			continue
		}
		clone := clonePayload(item)
		originalName := strings.TrimSpace(scalarString(clone[nameField]))
		name := originalName
		current := strings.ToLower(strings.TrimSpace(scalarString(clone["type"])))
		if isDutyStationName(name) && current == "engineering_object" && (len(entityCodes) == 0 || entityCodes["organization"]) {
			clone["type"] = "organization"
			current = "organization"
		} else if isProjectWork(name) && current == "organization" && (len(entityCodes) == 0 || entityCodes["engineering_object"]) {
			clone["type"] = "engineering_object"
			current = "engineering_object"
		}
		if cleaned := cleanGraphEntityName(name, current); cleaned != name {
			assignGraphName(clone, nameField, cleaned)
			name = cleaned
		}
		pieces := splitMergedFloodLimit(clone, batchText, nameField, chunkTexts)
		if len(pieces) == 0 {
			pieces = splitSemicolonConstraints(clone, batchText, nameField, chunkTexts)
		}
		if len(pieces) == 0 {
			if shouldSuppressGraphEntityName(current, name) {
				continue
			}
			if name != originalName {
				addGraphRename(rename, originalName, []string{name})
			}
			prepared = append(prepared, clone)
			continue
		}
		keptPieces := make([]map[string]any, 0, len(pieces))
		for _, piece := range pieces {
			pieceType := strings.ToLower(strings.TrimSpace(scalarString(piece["type"])))
			pieceName := strings.TrimSpace(scalarString(piece[nameField]))
			if pieceName == "" || shouldSuppressGraphEntityName(pieceType, pieceName) {
				continue
			}
			keptPieces = append(keptPieces, piece)
		}
		if len(keptPieces) == 0 {
			continue
		}
		pieces = keptPieces
		newNorms := make([]string, 0, len(pieces))
		for _, piece := range pieces {
			newNorms = append(newNorms, normMention(scalarString(piece[nameField])))
		}
		nameNorm := normMention(name)
		conflict := false
		for _, n := range newNorms {
			if taken[n] && n != nameNorm {
				conflict = true
				break
			}
		}
		if conflict {
			if shouldSuppressGraphEntityName(current, name) {
				continue
			}
			if name != originalName {
				addGraphRename(rename, originalName, []string{name})
			}
			prepared = append(prepared, clone)
			continue
		}
		renamed := make([]string, 0, len(pieces))
		for _, piece := range pieces {
			renamed = append(renamed, strings.TrimSpace(scalarString(piece[nameField])))
		}
		addGraphRename(rename, originalName, renamed)
		if name != originalName {
			addGraphRename(rename, name, renamed)
		}
		delete(taken, normMention(originalName))
		if nameNorm != normMention(originalName) {
			delete(taken, nameNorm)
		}
		for _, n := range newNorms {
			taken[n] = true
		}
		prepared = append(prepared, pieces...)
	}
	if len(rename) == 0 {
		return prepared, relations
	}
	expanded := make([]map[string]any, 0, len(relations))
	srcFields := []string{"source", "src", "from"}
	tgtFields := []string{"target", "tgt", "to"}
	for _, relation := range relations {
		if relation == nil {
			expanded = append(expanded, relation)
			continue
		}
		source := endpointText(relation, srcFields)
		target := endpointText(relation, tgtFields)
		sources := rename[source]
		if len(sources) == 0 {
			sources = []string{source}
		}
		targets := rename[target]
		if len(targets) == 0 {
			targets = []string{target}
		}
		for _, nextSource := range sources {
			for _, nextTarget := range targets {
				cloned := clonePayload(relation)
				wroteSource := false
				wroteTarget := false
				for _, field := range srcFields {
					if _, exists := cloned[field]; exists {
						cloned[field] = nextSource
						wroteSource = true
					}
				}
				for _, field := range tgtFields {
					if _, exists := cloned[field]; exists {
						cloned[field] = nextTarget
						wroteTarget = true
					}
				}
				if !wroteSource {
					cloned["source"] = nextSource
				}
				if !wroteTarget {
					cloned["target"] = nextTarget
				}
				expanded = append(expanded, cloned)
			}
		}
	}
	return prepared, expanded
}

var mergedFloodLimitNames = map[string]bool{"防洪限制水位": true, "汛限水位": true, "限制水位": true}
var dutyStationNames = map[string]bool{"岔口站": true, "马栏站": true, "枢纽站": true}
var repairMeasureTokens = []string{"回填", "灌浆", "压盖", "抢护", "削坡", "导渗", "压重", "充填", "反滤", "除险", "加固", "开挖", "抛石", "堵漏"}

var projectWorkTails = []string{
	"隧洞", "渡槽", "干渠", "支渠", "渠道", "渠首", "设施", "泵站", "电站",
	"管理房", "启闭机", "消力池", "护坦", "进水闸", "分水闸", "退水闸", "闸",
	"坝", "防浪墙", "桥", "公路", "供电系统",
}

func isDutyStationName(name string) bool {
	text := strings.TrimSpace(name)
	if dutyStationNames[text] || strings.HasSuffix(text, "管理站") {
		return true
	}
	if !strings.HasSuffix(text, "站") {
		return false
	}
	for _, suffix := range []string{"水文站", "水位站", "雨量站", "气象站"} {
		if strings.HasSuffix(text, suffix) {
			return false
		}
	}
	return !strings.Contains(text, "水文") && !strings.Contains(text, "水位") && !strings.Contains(text, "雨量")
}

func isProjectWork(name string) bool {
	text := strings.TrimSpace(name)
	if text == "" || strings.HasSuffix(text, "水库") || isDutyStationName(text) {
		return false
	}
	if containsAnyString(text, []string{"水文站", "水位站", "断面", "河道", "引水口"}) || strings.HasSuffix(text, "河") || strings.HasSuffix(text, "河流") {
		return false
	}
	for _, tail := range projectWorkTails {
		if strings.HasSuffix(text, tail) {
			return true
		}
	}
	return false
}

func isStationOrChannel(name string) bool {
	for _, token := range []string{"水文站", "水位站", "雨量站", "断面"} {
		if strings.Contains(name, token) {
			return true
		}
	}
	return false
}

func isCharacteristicConstraint(name string) bool {
	if containsAnyString(name, []string{"泄", "雨", "启动", "上报", "闸", "孔"}) {
		return false
	}
	for _, suffix := range []string{"水位", "库容", "洪峰流量", "蓄水量"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return containsAnyString(name, []string{"总库容", "死库容", "调洪库容", "兴利库容", "防洪库容"})
}

func isActivationConstraint(name string) bool {
	if strings.Contains(name, "折算") {
		return false
	}
	return containsAnyString(name, []string{"启动", "汛限", "雨量", "雨强", "入库", "面雨"})
}

func isResponseEntry(name string) bool {
	if isActivationConstraint(name) {
		return true
	}
	if containsAnyString(name, []string{"一遇", "裂缝", "渗水", "渗漏", "无法开启"}) {
		return true
	}
	return strings.Contains(name, "洪水") && (strings.Contains(name, "一般") || strings.Contains(name, "一遇"))
}

func floodLimitName(season, cited string) string {
	full := season + "汛限水位"
	if mentionInText(full, cited) {
		return full
	}
	if mentionInText(season, cited) {
		return season
	}
	return ""
}

var storageNumberRe = regexp.MustCompile(`\d{4,}(\.\d+)?`)

func splitMergedFloodLimit(item map[string]any, citedTextValue, nameField string, chunkTexts map[string]string) []map[string]any {
	name := strings.TrimSpace(scalarString(item[nameField]))
	if strings.ToLower(strings.TrimSpace(scalarString(item["type"]))) != "constraint" {
		return nil
	}
	if !mergedFloodLimitNames[name] {
		return nil
	}
	description := scalarString(item["description"])
	numbers := descriptionNumbers(description)
	if _, ok := numbers["786.8"]; !ok {
		return nil
	}
	if _, ok := numbers["788"]; !ok {
		return nil
	}
	mainName := floodLimitName("主汛期", citedTextValue)
	secondaryName := floodLimitName("次汛期", citedTextValue)
	if mainName == "" || secondaryName == "" || normMention(mainName) == normMention(secondaryName) {
		return nil
	}
	mainLevel := "786.8"
	if strings.Contains(description, "786.80") {
		mainLevel = "786.80"
	}
	secondaryLevel := "788"
	if strings.Contains(description, "788.00") {
		secondaryLevel = "788.00"
	}
	storages := storageNumberRe.FindAllString(description, -1)
	mainStorage, secondaryStorage := "", ""
	if len(storages) >= 2 {
		if strings.Index(description, "786") <= strings.Index(description, "788") {
			mainStorage, secondaryStorage = storages[0], storages[1]
		} else {
			mainStorage, secondaryStorage = storages[1], storages[0]
		}
	}
	label := "水位"
	if mentionInText("限制水位", citedTextValue) || mentionInText("汛限", citedTextValue) {
		label = "限制水位"
	}
	chunkIDs := make([]string, 0, len(chunkTexts))
	for chunkID := range chunkTexts {
		chunkIDs = append(chunkIDs, chunkID)
	}
	sort.Strings(chunkIDs)
	born := func(newName, level, storage string) map[string]any {
		clone := clonePayload(item)
		clone[nameField] = newName
		clone["aliases"] = []string{}
		text := label + level + "米"
		if storage != "" {
			text = text + "，对应库容" + storage
		}
		clone["description"] = text
		cited := rawChunkIDList(clone["source_chunk_ids"])
		cited = append([]string{}, cited...)
		for _, chunkID := range chunkIDs {
			if !containsString(cited, chunkID) && mentionInText(newName, chunkTexts[chunkID]) {
				cited = append(cited, chunkID)
			}
		}
		clone["source_chunk_ids"] = cited
		return clone
	}
	return []map[string]any{
		born(mainName, mainLevel, mainStorage),
		born(secondaryName, secondaryLevel, secondaryStorage),
	}
}

var gateClauseRe = regexp.MustCompile(`溢洪道[^;；]{0,40}闸门[^;；]{0,20}`)
var crackClauseRe = regexp.MustCompile(`大坝[^;；]{0,20}裂缝[^;；]{0,20}`)
var seepClauseRe = regexp.MustCompile(`[^;；]{0,12}渗水[^;；]{0,20}`)
var semicolonSplitRe = regexp.MustCompile(`[;；]`)

func splitSemicolonConstraints(item map[string]any, citedTextValue, nameField string, chunkTexts map[string]string) []map[string]any {
	if strings.ToLower(strings.TrimSpace(scalarString(item["type"]))) != "constraint" {
		return nil
	}
	name := strings.TrimSpace(scalarString(item[nameField]))
	description := scalarString(item["description"])
	combined := name + description
	if !strings.Contains(combined, ";") && !strings.Contains(combined, "；") {
		return nil
	}
	if !(isResponseEntry(name) || containsAnyString(combined, []string{"启动", "响应", "险情", "洪水", "裂缝", "渗水", "闸门"})) {
		return nil
	}
	if isCharacteristicConstraint(name) || name == "供水次序" || name == "优先满足城镇居民生活用水" {
		return nil
	}
	rawParts := semicolonSplitRe.Split(description, -1)
	parts := make([]string, 0, len(rawParts))
	for _, chunk := range rawParts {
		chunk = strings.Trim(chunk, " ，,。.；;")
		if utf8.RuneCountInString(chunk) >= 3 {
			parts = append(parts, chunk)
		}
	}
	if len(parts) < 2 {
		return nil
	}
	triggerTokens := []string{"洪水", "裂缝", "渗水", "渗漏", "闸门", "无法开启", "滑坡", "管涌", "漫顶", "水位", "流量", "降雨", "险情", "突发事件"}
	triggered := 0
	for _, chunk := range parts {
		if containsAnyString(chunk, triggerTokens) {
			triggered++
		}
	}
	if triggered < 2 {
		return nil
	}
	chunkIDs := make([]string, 0, len(chunkTexts))
	for chunkID := range chunkTexts {
		chunkIDs = append(chunkIDs, chunkID)
	}
	sort.Strings(chunkIDs)
	var pieces []map[string]any
	seen := map[string]bool{}
	for _, chunk := range parts {
		var newName string
		if strings.Contains(chunk, "其他") && containsAnyString(chunk, []string{"不可预见", "突发事件", "需要启动"}) {
			label := "其他不可预见的突发事件"
			if mentionInText(label, citedTextValue) {
				newName = label
			}
		} else {
			if m := gateClauseRe.FindString(chunk); m != "" {
				newName = strings.TrimSpace(m)
			} else if m := crackClauseRe.FindString(chunk); m != "" {
				newName = strings.TrimSpace(m)
			} else if m := seepClauseRe.FindString(chunk); m != "" && strings.Contains(chunk, "下游坡") {
				newName = strings.TrimSpace(m)
			} else {
				// A clause none of the extraction regexes recognize must not
				// surface as a hard-cut 30-rune fragment ("（SL252-20",
				// "在对应水位772."); cut at a punctuation boundary or drop it.
				newName = truncateNameAtBoundary(chunk, 30)
				if newName == "" {
					continue
				}
			}
		}
		norm := normMention(newName)
		if norm == "" || seen[norm] {
			continue
		}
		if !(mentionInText(newName, citedTextValue) || strings.Contains(normMention(citedTextValue), norm)) {
			continue
		}
		seen[norm] = true
		clone := clonePayload(item)
		clone[nameField] = newName
		clone["name"] = newName
		clone["aliases"] = []string{}
		clone["description"] = truncateRunes(chunk, 200)
		cited := rawChunkIDList(item["source_chunk_ids"])
		cited = append([]string{}, cited...)
		for _, chunkID := range chunkIDs {
			if !containsString(cited, chunkID) && mentionInText(newName, chunkTexts[chunkID]) {
				cited = append(cited, chunkID)
			}
		}
		clone["source_chunk_ids"] = cited
		pieces = append(pieces, clone)
	}
	if len(pieces) < 2 {
		return nil
	}
	return pieces
}

func descriptionNames(description string, candidates []string, entityNames []string) []string {
	if description == "" {
		return nil
	}
	var out []string
	for _, name := range candidates {
		if name != "" && mentionAny([]string{name}, description, entityNames...) {
			out = append(out, name)
		}
	}
	return out
}

func descriptionRejects(owner map[string]any, otherName string, sameTypeNames, entityNames []string) bool {
	named := descriptionNames(scalarString(owner["description"]), sameTypeNames, entityNames)
	if len(named) == 0 {
		return false
	}
	return !containsString(named, otherName)
}

func descriptionRejectsPair(entities []map[string]any, sourceName, targetName string) bool {
	byName := map[string]map[string]any{}
	var names []string
	for _, entity := range entities {
		if entity == nil {
			continue
		}
		name := strings.TrimSpace(scalarString(entity["name"]))
		if _, exists := byName[name]; !exists {
			names = append(names, name)
		}
		byName[name] = entity
	}
	source := byName[sourceName]
	target := byName[targetName]
	if source == nil || target == nil {
		return false
	}
	sourceType := strings.ToLower(strings.TrimSpace(scalarString(source["type"])))
	targetType := strings.ToLower(strings.TrimSpace(scalarString(target["type"])))
	var sourcesOfType, targetsOfType []string
	for _, name := range names {
		entity := byName[name]
		typ := strings.ToLower(strings.TrimSpace(scalarString(entity["type"])))
		if typ == sourceType {
			sourcesOfType = append(sourcesOfType, name)
		}
		if typ == targetType {
			targetsOfType = append(targetsOfType, name)
		}
	}
	return descriptionRejects(source, targetName, targetsOfType, names) ||
		descriptionRejects(target, sourceName, sourcesOfType, names)
}

func splitClauses(description string) []string {
	return strings.FieldsFunc(description, func(r rune) bool {
		switch r {
		case '。', '！', '？', '；', '\n':
			return true
		}
		return false
	})
}

func descriptionEvidence(ownerName string, owner map[string]any, otherName string, entityNames []string) string {
	description := strings.TrimSpace(scalarString(owner["description"]))
	if len(descriptionNames(description, []string{otherName}, entityNames)) == 0 {
		return ""
	}
	for _, clause := range splitClauses(description) {
		clause = strings.TrimSpace(clause)
		if len(descriptionNames(clause, []string{otherName}, entityNames)) == 0 {
			continue
		}
		if mentionAny([]string{ownerName}, clause, entityNames...) {
			return clause
		}
		return ownerName + "：" + clause
	}
	return ""
}

func entityChunkIDs(entity map[string]any) []string {
	if entity == nil {
		return nil
	}
	ids := rawChunkIDList(entity["source_chunk_ids"])
	out := make([]string, 0, len(ids))
	for _, chunkID := range ids {
		chunkID = strings.TrimSpace(chunkID)
		if chunkID != "" {
			out = append(out, chunkID)
		}
	}
	return out
}

func sharedCooccurrenceChunks(sourceNames, targetNames []string, srcEnt, tgtEnt map[string]any, chunkTexts map[string]string) []string {
	if len(chunkTexts) == 0 {
		return nil
	}
	cited := map[string]bool{}
	for _, id := range entityChunkIDs(srcEnt) {
		cited[id] = true
	}
	for _, id := range entityChunkIDs(tgtEnt) {
		cited[id] = true
	}
	chunkIDs := make([]string, 0, len(chunkTexts))
	for id := range chunkTexts {
		chunkIDs = append(chunkIDs, id)
	}
	sort.Strings(chunkIDs)
	var shared []string
	for _, chunkID := range chunkIDs {
		text := chunkTexts[chunkID]
		if strings.TrimSpace(text) == "" {
			continue
		}
		if mentionAny(sourceNames, text) && mentionAny(targetNames, text) {
			shared = append(shared, chunkID)
		}
	}
	prioritized := make([]string, 0, len(shared))
	for _, id := range shared {
		if cited[id] {
			prioritized = append(prioritized, id)
		}
	}
	for _, id := range shared {
		if !cited[id] {
			prioritized = append(prioritized, id)
		}
	}
	return prioritized
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

// filterGraphCandidates mirrors _struct_filter_graph_candidates plus the
// flattened verify step: accepted relations are marked confidence=verified and
// Python-internal evidence markers are stripped. The fourth return value is
// the number of exact entity mentions folded during collapse/dedupe.
func filterGraphCandidates(items, relations []map[string]any, parserConfig map[string]any, chunkTexts map[string]string) ([]map[string]any, []map[string]any, [][]string, int) {
	items, relations = prepareGraphItems(items, relations, parserConfig, chunkTexts)
	entityCodes := allowedTypeCodes(parserConfig, "entity")
	relationCodes := allowedTypeCodes(parserConfig, "relation")
	nameField := EntityIDField(parserConfig)
	keptEntities := make([]map[string]any, 0, len(items))

	for _, item := range items {
		if item == nil {
			continue
		}
		if len(entityCodes) > 0 && payloadTypeCode(item, entityCodes) == "" {
			continue
		}
		name := strings.TrimSpace(scalarString(item[nameField]))
		if name == "" || isInvalidSentinel(name) {
			continue
		}
		cited := anchorEntityCitations(item, chunkTexts, nameField)
		if len(cited) == 0 {
			continue
		}
		item["source_chunk_ids"] = cited
		citedTextValue := ""
		{
			var parts []string
			for _, chunkID := range cited {
				parts = append(parts, chunkTexts[chunkID])
			}
			citedTextValue = strings.Join(parts, "\n")
		}
		if shouldDropResponseStage(item, chunkTexts, nameField) {
			continue
		}
		grounded := adoptCitedEntityName(item, citedTextValue, nameField)
		if grounded == nil {
			continue
		}
		item = grounded
		item["source_chunk_ids"] = anchorEntityCitations(item, chunkTexts, nameField)
		if len(rawChunkIDList(item["source_chunk_ids"])) == 0 {
			continue
		}
		item["aliases"] = entityAliases(item, citedText(item, chunkTexts))
		if len(entityCodes) > 0 {
			item["type"] = payloadTypeCode(item, entityCodes)
		}
		keptEntities = append(keptEntities, item)
	}

	collapsed, foldedCollapse := collapseAlignedEntities(keptEntities, chunkTexts, nameField)
	keptEntities, foldedExact := dedupeEntitiesExact(collapsed, nameField, chunkTexts)
	folded := foldedCollapse + foldedExact

	byName := map[string]string{}
	for _, item := range keptEntities {
		key := normMention(scalarString(item[nameField]))
		display := strings.TrimSpace(scalarString(item[nameField]))
		byName[key] = display
	}
	aliasNames := map[string][]string{}
	for _, item := range keptEntities {
		canonical := strings.TrimSpace(scalarString(item[nameField]))
		aliasNames[canonical] = []string{}
		for _, alias := range rawAliases(item["aliases"]) {
			key := normMention(alias)
			if key == "" {
				continue
			}
			if _, exists := byName[key]; exists {
				continue
			}
			byName[key] = canonical
			aliasNames[canonical] = append(aliasNames[canonical], alias)
		}
	}

	srcFields := []string{"source", "src", "from"}
	tgtFields := []string{"target", "tgt", "to"}
	entityByName := map[string]map[string]any{}
	var entityNames []string
	for _, item := range keptEntities {
		name := strings.TrimSpace(scalarString(item[nameField]))
		if _, exists := entityByName[name]; !exists {
			entityNames = append(entityNames, name)
		}
		entityByName[name] = item
	}

	keptRelations := make([]map[string]any, 0, len(relations))
	evidences := make([][]string, 0, len(relations))
	for _, relation := range relations {
		if relation == nil {
			continue
		}
		mappedType := ""
		if len(relationCodes) > 0 {
			mappedType = payloadTypeCode(relation, relationCodes)
		}
		if len(relationCodes) > 0 && mappedType == "" && !relationCodes["other"] {
			continue
		}
		description := strings.TrimSpace(scalarString(relation["description"]))
		source := endpointText(relation, srcFields)
		target := endpointText(relation, tgtFields)
		sourceName := byName[normMention(source)]
		targetName := byName[normMention(target)]
		if sourceName == "" || targetName == "" || sourceName == targetName {
			continue
		}
		sourceNames := append([]string{sourceName}, aliasNames[sourceName]...)
		targetNames := append([]string{targetName}, aliasNames[targetName]...)
		srcEnt := entityByName[sourceName]
		tgtEnt := entityByName[targetName]
		cited := cleanCitedIDs(relation["source_chunk_ids"], chunkTexts)
		if len(cited) == 0 {
			shared := sharedCooccurrenceChunks(sourceNames, targetNames, srcEnt, tgtEnt, chunkTexts)
			if len(shared) > 3 {
				shared = shared[:3]
			}
			cited = shared
		}
		if len(cited) == 0 {
			union := unionChunkIDs(entityChunkIDs(srcEnt), entityChunkIDs(tgtEnt))
			var filtered []string
			for _, id := range union {
				if _, ok := chunkTexts[id]; ok {
					filtered = append(filtered, id)
				}
			}
			if len(filtered) > 2 {
				filtered = filtered[:2]
			}
			cited = filtered
		}
		if len(cited) == 0 {
			continue
		}
		if mappedType == "precedes" {
			// An 或-joined pair in the cited text is an either/or branch, not
			// an ordered step ("直至低洞闸门全开或溢洪道闸门全部开启"); keeping
			// it as precedes asserts a false sequence.
			var citedAll strings.Builder
			for _, chunkID := range cited {
				citedAll.WriteString(chunkTexts[chunkID])
				citedAll.WriteString("\n")
			}
			if alternativeJoinedEndpoints(sourceName, targetName, citedAll.String()) {
				continue
			}
		}
		coOccur := false
		for _, chunkID := range cited {
			text, ok := chunkTexts[chunkID]
			if !ok {
				continue
			}
			if mentionAny(sourceNames, text) && mentionAny(targetNames, text) {
				coOccur = true
				break
			}
		}
		if descriptionRejectsPair(keptEntities, sourceName, targetName) && !coOccur {
			continue
		}
		var evidence []string
		var evidenceCited []string
		addEvidenceChunk := func(chunkID string) {
			if chunkID != "" && !containsString(evidenceCited, chunkID) {
				evidenceCited = append(evidenceCited, chunkID)
			}
		}
		combinedMask := append(append([]string{}, sourceNames...), targetNames...)
		for _, chunkID := range cited {
			chunkTextValue := chunkTexts[chunkID]
			sentences := evidenceSentencesAny(chunkTextValue, sourceNames, targetNames, combinedMask, 3)
			if len(sentences) > 0 {
				evidence = append(evidence, sentences...)
				addEvidenceChunk(chunkID)
			}
			if len(evidence) >= 3 {
				evidence = evidence[:3]
				break
			}
		}
		effectiveRelationCodes := relationCodes
		if len(effectiveRelationCodes) == 0 {
			effectiveRelationCodes = map[string]bool{"part_of": true}
		}
		if len(evidence) == 0 && payloadTypeCode(relation, effectiveRelationCodes) == "part_of" {
			for _, chunkID := range cited {
				headingEvidence := headingPartEvidence(chunkTexts[chunkID], sourceNames, targetNames)
				if headingEvidence != "" {
					evidence = []string{headingEvidence}
					addEvidenceChunk(chunkID)
					break
				}
			}
		}
		if len(evidence) == 0 {
			for _, chunkID := range cited {
				window := passageWindow(chunkTexts[chunkID], sourceNames, targetNames, 800)
				if window != "" {
					evidence = []string{window}
					addEvidenceChunk(chunkID)
					break
				}
			}
		}
		if len(evidence) == 0 {
			parts := make([]string, 0, len(cited))
			for _, chunkID := range cited {
				parts = append(parts, chunkTexts[chunkID])
			}
			citedJoined := strings.Join(parts, "\n")
			srcEntity := entityByName[sourceName]
			tgtEntity := entityByName[targetName]
			clause := ""
			if srcEntity != nil && tgtEntity != nil {
				clause = descriptionEvidence(sourceName, srcEntity, targetName, entityNames)
				if clause == "" {
					clause = descriptionEvidence(targetName, tgtEntity, sourceName, entityNames)
				}
			}
			if clause != "" && len(cited) > 0 {
				srcIDs := []string{}
				if srcEntity != nil {
					srcIDs = entityChunkIDs(srcEntity)
				}
				tgtIDs := []string{}
				if tgtEntity != nil {
					tgtIDs = entityChunkIDs(tgtEntity)
				}
				tied := false
				for _, cid := range cited {
					if containsString(srcIDs, cid) || containsString(tgtIDs, cid) {
						tied = true
						break
					}
				}
				coCited := mentionAny(sourceNames, citedJoined) && mentionAny(targetNames, citedJoined)
				if tied || coCited {
					evidence = []string{truncateRunes(clause, 480)}
					for _, cid := range cited {
						if tied && !containsString(srcIDs, cid) && !containsString(tgtIDs, cid) {
							continue
						}
						addEvidenceChunk(cid)
					}
				}
			}
		}
		if len(evidence) == 0 {
			for _, chunkID := range cited {
				text := chunkTexts[chunkID]
				if !mentionAny(sourceNames, text) || !mentionAny(targetNames, text) {
					continue
				}
				snippet := passageWindow(text, sourceNames, targetNames, 800)
				if snippet == "" {
					snippet = strings.TrimSpace(truncateRunes(text, 320))
				}
				if snippet != "" {
					evidence = []string{truncateRunes(snippet, 480)}
					addEvidenceChunk(chunkID)
					break
				}
			}
		}
		if len(evidence) == 0 {
			continue
		}
		if description == "" {
			description = strings.TrimSpace(truncateRunes(evidence[0], 200))
		}
		if description == "" {
			continue
		}
		for _, field := range srcFields {
			if _, exists := relation[field]; exists {
				relation[field] = sourceName
			}
		}
		for _, field := range tgtFields {
			if _, exists := relation[field]; exists {
				relation[field] = targetName
			}
		}
		if _, ok := relation["source"]; !ok {
			if _, ok := relation["src"]; !ok {
				if _, ok := relation["from"]; !ok {
					relation["source"] = sourceName
				}
			}
		}
		if _, ok := relation["target"]; !ok {
			if _, ok := relation["tgt"]; !ok {
				if _, ok := relation["to"]; !ok {
					relation["target"] = targetName
				}
			}
		}
		relation["description"] = description
		if len(evidenceCited) > 0 {
			cited = evidenceCited
		}
		relation["source_chunk_ids"] = cited
		if len(relationCodes) > 0 {
			if mappedType != "" {
				relation["type"] = mappedType
			} else {
				relation["type"] = "other"
			}
		}
		delete(relation, "heading_composition")
		delete(relation, "_graph_evidence_kind")
		relation["confidence"] = "verified"
		keptRelations = append(keptRelations, relation)
		evidences = append(evidences, evidence)
	}
	return keptEntities, keptRelations, evidences, folded
}
