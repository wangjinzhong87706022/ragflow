package structure

import (
	_ "embed"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// reservoir_alignment.yaml is the entity alignment table shared by extraction
// prompts, graph filtering, and merge adjudication. It lives outside
// global_rules so it can grow past the template character limit.
//
//go:embed reservoir_alignment.yaml
var embeddedAlignmentYAML []byte

type alignmentRow struct {
	entityType string
	key        string
	canonical  string
	forms      []string
	// excludeForms explicitly forbids aliasing a surface form to this row.
	excludeForms []string
	// matchAny/require describe an anchor rule whose canonical spelling is
	// synthesized rather than literal in the source (e.g. 主汛期汛限水位).
	// A chunk anchors the row when any matchAny token is present and every
	// require token (typically the numeric level) is present.
	matchAny []string
	require  []string
}

type alignmentTable struct {
	prompt string
	rows   []alignmentRow
}

type alignmentYAMLFile struct {
	Prompt  string `yaml:"prompt"`
	Aliases []struct {
		Type         string   `yaml:"type"`
		Key          string   `yaml:"key"`
		Canonical    string   `yaml:"canonical"`
		Forms        []string `yaml:"forms"`
		ExcludeForms []string `yaml:"exclude_forms"`
		MatchAny     []string `yaml:"match_any"`
		Require      []string `yaml:"require"`
	} `yaml:"aliases"`
}

var (
	alignmentOnce sync.Once
	alignmentData alignmentTable
)

func loadAlignmentTable() alignmentTable {
	alignmentOnce.Do(func() {
		var parsed alignmentYAMLFile
		if err := yaml.Unmarshal(embeddedAlignmentYAML, &parsed); err != nil {
			alignmentData = alignmentTable{}
			return
		}
		table := alignmentTable{prompt: strings.TrimSpace(parsed.Prompt)}
		for _, item := range parsed.Aliases {
			trimAll := func(values []string) []string {
				var out []string
				for _, value := range values {
					if trimmed := strings.TrimSpace(value); trimmed != "" {
						out = append(out, trimmed)
					}
				}
				return out
			}
			forms := trimAll(item.Forms)
			excludeForms := trimAll(item.ExcludeForms)
			matchAny := trimAll(item.MatchAny)
			require := trimAll(item.Require)
			entityType := strings.ToLower(strings.TrimSpace(item.Type))
			key := strings.TrimSpace(item.Key)
			canonical := strings.TrimSpace(item.Canonical)
			if entityType != "" && key != "" && canonical != "" && (len(forms) > 0 || len(matchAny) > 0) {
				table.rows = append(table.rows, alignmentRow{
					entityType:   entityType,
					key:          key,
					canonical:    canonical,
					forms:        forms,
					excludeForms: excludeForms,
					matchAny:     matchAny,
					require:      require,
				})
			}
		}
		alignmentData = table
	})
	return alignmentData
}

func alignmentPrompt() string {
	return loadAlignmentTable().prompt
}

func alignmentRows() []alignmentRow {
	return loadAlignmentTable().rows
}

// normMention mirrors _struct_norm_mention: strip whitespace, case-fold.
func normMention(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}

// groundingNorm strips whitespace and punctuation and case-folds so a name
// matches its source spelling even when the model adds or drops commas,
// parentheses, quotes, or spaces.
func groundingNorm(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// mentionGroundedInText reports whether name occurs in text under the
// whitespace/punctuation-insensitive grounding match. Names shorter than two
// normalized runes are too ambiguous to ground.
func mentionGroundedInText(name, text string) bool {
	needle := groundingNorm(name)
	if utf8.RuneCountInString(needle) < 2 {
		return false
	}
	return strings.Contains(groundingNorm(text), needle)
}

var ontologyEntityTypes = map[string]bool{
	"event":              true,
	"response_stage":     true,
	"engineering_object": true,
	"measure":            true,
	"organization":       true,
	"person":             true,
	"resource":           true,
	"constraint":         true,
	"hazard":             true,
	"dispatch":           true,
}

var stageColors = []string{"蓝色", "黄色", "橙色", "红色"}

var stageLevels = []string{"Ⅳ", "Ⅲ", "Ⅱ", "Ⅰ"}

var asciiRomanLevels = [][2]string{
	{"III", "Ⅲ"},
	{"II", "Ⅱ"},
	{"IV", "Ⅳ"},
	{"I", "Ⅰ"},
}

func alignmentRowFor(entityType, name string) *alignmentRow {
	norm := normMention(name)
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	if norm == "" {
		return nil
	}
	rows := alignmentRows()
	for i := range rows {
		row := &rows[i]
		if row.entityType != entityType {
			continue
		}
		if normMention(row.canonical) == norm {
			return row
		}
		for _, form := range row.forms {
			if normMention(form) == norm {
				return row
			}
		}
	}
	return nil
}

// AlignmentCanonical returns the explicit alignment-row canonical for any of
// the supplied surface forms/aliases of entityType. It is exported for the
// dataset merge so both levels select the same canonical entity name.
func AlignmentCanonical(entityType string, names ...string) string {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	if entityType == "" {
		return ""
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if row := alignmentRowFor(entityType, name); row != nil {
			return row.canonical
		}
	}
	return ""
}

// AlignmentAliasExcluded reports whether canonical and alias are explicitly
// declared non-aliases by an alignment row's exclude_forms list. The check is
// symmetric: either side may be the row's canonical/form.
func AlignmentAliasExcluded(entityType, canonical, alias string) bool {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	canonicalNorm := normMention(canonical)
	aliasNorm := normMention(alias)
	if entityType == "" || canonicalNorm == "" || aliasNorm == "" || canonicalNorm == aliasNorm {
		return false
	}
	rows := alignmentRows()
	for i := range rows {
		row := &rows[i]
		if row.entityType != entityType || len(row.excludeForms) == 0 {
			continue
		}
		for _, excludedForm := range row.excludeForms {
			if normMention(excludedForm) == aliasNorm {
				if alignmentRowMatchesName(*row, canonicalNorm) {
					return true
				}
			}
			if normMention(excludedForm) == canonicalNorm {
				if alignmentRowMatchesName(*row, aliasNorm) {
					return true
				}
			}
		}
	}
	return false
}

func alignmentRowMatchesName(row alignmentRow, nameNorm string) bool {
	if nameNorm == "" {
		return false
	}
	if normMention(row.canonical) == nameNorm {
		return true
	}
	for _, form := range row.forms {
		if normMention(form) == nameNorm {
			return true
		}
	}
	return false
}

// stageLevel mirrors _struct_stage_level. ASCII roman numerals are matched
// before unicode forms, with a negative A-Z lookbehind and "级" lookahead.
func stageLevel(name string) string {
	text := name
	for _, pair := range asciiRomanLevels {
		asciiLvl, level := pair[0], pair[1]
		needle := asciiLvl + "级"
		for idx := 0; idx+len(needle) <= len(text); idx++ {
			if !strings.HasPrefix(text[idx:], needle) {
				continue
			}
			if idx > 0 && text[idx-1] >= 'A' && text[idx-1] <= 'Z' {
				continue
			}
			return level
		}
	}
	for _, level := range stageLevels {
		if strings.Contains(text, level) {
			return level
		}
	}
	return ""
}

// alignmentIdentity mirrors _struct_alignment_identity: returns
// (unique_key, suggested_canonical). Empty key means not aligned.
func alignmentIdentity(entityType, name, text string) (string, string) {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	name = strings.TrimSpace(name)
	if name == "" || !ontologyEntityTypes[entityType] {
		return "", ""
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		return entityType + ":" + row.key, row.canonical
	}
	if entityType == "response_stage" {
		level := stageLevel(name)
		for _, label := range []string{"控制泄流", "自由泄流", "回落控泄", "滞洪"} {
			if strings.Contains(name, label) && level == "" {
				return "response_stage:泄流:" + label, ""
			}
		}
		if level == "" {
			return "response_stage:" + normMention(name), ""
		}
		if strings.Contains(name, "防御") && !strings.Contains(name, "标准") && !strings.Contains(name, "重点") {
			return "response_stage:防御:" + level, level + "级防御"
		}
		for _, color := range stageColors {
			if strings.Contains(name, color) {
				return "response_stage:大坝预警:" + level + ":" + color, level + "级" + color + "预警"
			}
		}
		if strings.Contains(name, "抢险") {
			return "response_stage:抢险:" + level, level + "级应急抢险响应"
		}
		if strings.Contains(name, "应急响应") {
			return "response_stage:大坝响应:" + level, level + "级应急响应"
		}
		if strings.Contains(name, "预警") {
			return "response_stage:预警级别:" + level, ""
		}
		if strings.Contains(name, "响应") {
			blob := text
			if strings.Contains(blob, "应急抢险") && !strings.Contains(blob, "大坝安全") {
				return "response_stage:抢险:" + level, level + "级应急抢险响应"
			}
			if strings.Contains(blob, "大坝安全") && !strings.Contains(blob, "应急抢险") {
				return "response_stage:大坝响应:" + level, level + "级应急响应"
			}
			return "response_stage:响应:" + level + ":" + normMention(name), ""
		}
		return "response_stage:" + normMention(name), ""
	}
	if entityType == "constraint" {
		if strings.Contains(name, "主汛期") && !strings.Contains(name, "次汛期") &&
			(strings.Contains(name, "汛限") || strings.Contains(name, "水位") || name == "主汛期" || name == "主汛期汛限水位") {
			return "constraint:汛限:主", "主汛期汛限水位"
		}
		if strings.Contains(name, "次汛期") &&
			(strings.Contains(name, "汛限") || strings.Contains(name, "水位") || name == "次汛期" || name == "次汛期汛限水位") {
			return "constraint:汛限:次", "次汛期汛限水位"
		}
		if strings.Contains(name, "一般情况") {
			return "constraint:上报:一般", ""
		}
		if strings.Contains(name, "严重情况") {
			return "constraint:上报:严重", ""
		}
		if strings.Contains(name, "紧急情况") {
			return "constraint:上报:紧急", ""
		}
	}
	if entityType == "measure" {
		if strings.Contains(name, "溢洪道") && strings.Contains(name, "全开") {
			return "measure:溢洪道全开", ""
		}
		if strings.Contains(name, "溢洪道") && (strings.Contains(name, "局部") || strings.Contains(name, "部分")) && strings.Contains(name, "开") {
			return "measure:溢洪道局部开启", ""
		}
		if (strings.Contains(name, "低洞") || strings.Contains(name, "低放水洞") || strings.Contains(name, "低输水洞")) && strings.Contains(name, "全开") {
			return "measure:低洞全开", ""
		}
	}
	return "", ""
}

func resolveAlignmentCanonical(entityType, name, description string) string {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		return strings.TrimSpace(row.canonical)
	}
	_, suggested := alignmentIdentity(entityType, name, description)
	return strings.TrimSpace(suggested)
}

// canonicalizeEntityPayload rewrites an entity to its alignment canonical name.
// cited is the text of the entity's cited chunks; when non-empty the canonical
// name (and any alignment-row form) must appear in that text, otherwise the
// surface form is kept so the row stays grounded. docText is the joined text of
// every chunk in the document ("" disables the fallback). It lets a name that
// is itself a registered alignment form rename even when its cited chunk is
// damaged — e.g. a roster whose name characters the parser truncated — as long
// as the full canonical form appears somewhere else in the same document. A
// canonical that appears nowhere in the document can never be introduced here,
// so a fabricated name stays blocked, and rows matched only through an alias
// keep the strict cited-chunk requirement.
func canonicalizeEntityPayload(payload map[string]any, cited, docText string) (map[string]any, map[string]string) {
	aliasesOut := map[string]string{}
	if payload == nil {
		return payload, aliasesOut
	}
	entityType := strings.ToLower(strings.TrimSpace(stringOf(payload["type"])))
	name := strings.TrimSpace(stringOf(payload["name"]))
	if name == "" {
		return payload, aliasesOut
	}
	description := stringOf(payload["description"])
	row := alignmentRowFor(entityType, name)
	rowMatchedByName := row != nil
	if row == nil {
		// The model may have emitted a surface form as an alias alongside a
		// short/truncated name (e.g. name "中心" + alias "陕西省…"). An explicit
		// alignment row named by a grounded alias is authoritative.
		for _, alias := range rawAliases(payload["aliases"]) {
			if matched := alignmentRowFor(entityType, alias); matched != nil {
				row = matched
				break
			}
		}
	}
	canonical := ""
	if row != nil {
		canonical = strings.TrimSpace(row.canonical)
	} else {
		canonical = resolveAlignmentCanonical(entityType, name, description)
	}
	if canonical == "" {
		canonical = name
	}
	// Even explicit alignment rows only rename to a canonical name that is
	// grounded in the cited chunk; otherwise the grounded surface form stays.
	grounded := cited == "" || mentionGroundedInText(canonical, cited)
	if !grounded && rowMatchedByName && docText != "" {
		// The name itself is a registered alignment form, so it is a governed
		// surface form rather than a model fabrication. When the cited chunk
		// lost characters to the parser, document-level grounding of the
		// canonical is enough to rename.
		grounded = mentionGroundedInText(canonical, docText)
	}
	if canonical != name && grounded {
		oldName := name
		payload["name"] = canonical
		if cited == "" || mentionGroundedInText(oldName, cited) {
			appendAliasPayload(payload, oldName)
		}
		aliasesOut[oldName] = canonical
		name = canonical
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		for _, form := range row.forms {
			form = strings.TrimSpace(form)
			if form == "" || normMention(form) == normMention(name) {
				continue
			}
			if cited != "" && !mentionGroundedInText(form, cited) {
				continue
			}
			appendAliasPayload(payload, form)
			if form != canonical {
				if _, ok := aliasesOut[form]; !ok {
					aliasesOut[form] = canonical
				}
			}
		}
	}
	return payload, aliasesOut
}

func alignmentPromptApplies(payloads ...map[string]any) bool {
	for _, payload := range payloads {
		if payload == nil {
			continue
		}
		name := stringOf(payload["name"])
		blob := name + "\n" + stringOf(payload["description"])
		if strings.Contains(blob, "桃曲坡") || strings.Contains(blob, "汛限") || stageLevel(name) != "" {
			return true
		}
		if alignmentKey(stringOf(payload["type"]), name, blob) != "" {
			return true
		}
	}
	return false
}

func alignmentKey(entityType, name, text string) string {
	key, _ := alignmentIdentity(entityType, name, text)
	return key
}

func alignmentVerdict(existing, incoming map[string]any) string {
	existingType := strings.ToLower(strings.TrimSpace(stringOf(existing["type"])))
	incomingType := strings.ToLower(strings.TrimSpace(stringOf(incoming["type"])))
	if strings.TrimSpace(stringOf(existing["name"])) == "" ||
		strings.TrimSpace(stringOf(incoming["name"])) == "" ||
		existingType == "" || incomingType == "" {
		return "unknown"
	}
	if existingType != incomingType {
		return "reject"
	}
	existingKey := alignmentKey(existingType, stringOf(existing["name"]), stringOf(existing["description"]))
	incomingKey := alignmentKey(incomingType, stringOf(incoming["name"]), stringOf(incoming["description"]))
	if existingKey != "" && incomingKey != "" {
		if existingKey == incomingKey {
			return "merge"
		}
		return "reject"
	}
	if (existingKey != "" || incomingKey != "") &&
		normMention(stringOf(existing["name"])) != normMention(stringOf(incoming["name"])) {
		return "reject"
	}
	return "unknown"
}

func alignedCanonical(payloads []map[string]any) string {
	var names []string
	var keys []string
	entityType := ""
	for _, payload := range payloads {
		if payload == nil {
			continue
		}
		name := strings.TrimSpace(stringOf(payload["name"]))
		if name == "" {
			continue
		}
		names = append(names, name)
		if entityType == "" {
			entityType = strings.ToLower(strings.TrimSpace(stringOf(payload["type"])))
		}
		key, _ := alignmentIdentity(entityType, name, stringOf(payload["description"]))
		if key != "" {
			keys = append(keys, key)
		}
	}
	if len(names) == 0 || len(keys) == 0 {
		return ""
	}
	seenKeys := map[string]bool{}
	for _, key := range keys {
		if !seenKeys[key] {
			seenKeys[key] = true
		}
	}
	if len(seenKeys) != 1 {
		return ""
	}
	alignKey := keys[0]
	for _, row := range alignmentRows() {
		if row.entityType == entityType && entityType+":"+row.key == alignKey {
			return strings.TrimSpace(row.canonical)
		}
	}
	for _, name := range names {
		canonical := resolveAlignmentCanonical(entityType, name, stringOf(payloads[0]["description"]))
		if canonical != "" {
			return canonical
		}
	}
	_, suggested := alignmentIdentity(entityType, names[0], "")
	return suggested
}

func payloadAliases(payload map[string]any) []string {
	if payload == nil {
		return nil
	}
	return rawAliases(payload["aliases"])
}

func rawAliases(v any) []string {
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			return []string{s}
		}
	case []string:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := strings.TrimSpace(stringOf(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// entityAliases filters the entity's alias list. Short aliases (under four
// runes) are kept only when they appear in the cited text; otherwise they are
// dropped as too ambiguous, even when they are a known alignment row form.
func entityAliases(item map[string]any, cited string) []string {
	raw := rawAliases(item["aliases"])
	if len(raw) == 0 {
		return []string{}
	}
	name := strings.TrimSpace(stringOf(item["name"]))
	nameNorm := normMention(name)
	entityType := strings.ToLower(strings.TrimSpace(stringOf(item["type"])))
	description := stringOf(item["description"])
	hostKey := alignmentKey(entityType, name, description)
	aliases := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, alias := range raw {
		text := strings.TrimSpace(alias)
		textNorm := normMention(text)
		if textNorm == "" || textNorm == nameNorm || seen[text] {
			continue
		}
		if AlignmentAliasExcluded(entityType, name, text) {
			continue
		}
		aliasKey := alignmentKey(entityType, text, description)
		if hostKey != "" && aliasKey != "" && hostKey != aliasKey {
			continue
		}
		if cited != "" && !mentionInText(text, cited) {
			continue
		}
		if utf8.RuneCountInString(textNorm) < 4 {
			if cited == "" || !mentionInText(text, cited) {
				continue
			}
		}
		seen[text] = true
		aliases = append(aliases, text)
	}
	return aliases
}

func citedText(item map[string]any, chunkTexts map[string]string) string {
	ids := rawChunkIDList(item["source_chunk_ids"])
	var parts []string
	for _, chunkID := range ids {
		text := chunkTexts[strings.TrimSpace(chunkID)]
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func rawChunkIDList(v any) []string {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s := stringOf(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func appendAliasPayload(item map[string]any, alias string) {
	alias = strings.TrimSpace(alias)
	name := strings.TrimSpace(stringOf(item["name"]))
	if alias == "" || normMention(alias) == normMention(name) {
		return
	}
	aliases := payloadAliases(item)
	aliasNorm := normMention(alias)
	for _, existing := range aliases {
		if existing == alias || normMention(existing) == aliasNorm {
			return
		}
	}
	aliases = append(aliases, alias)
	item["aliases"] = aliases
}

func groundAlignmentName(item map[string]any, cited, nameField string) map[string]any {
	entityType := strings.ToLower(strings.TrimSpace(stringOf(item["type"])))
	name := strings.TrimSpace(stringOf(item[nameField]))
	_, suggested := alignmentIdentity(entityType, name, cited)
	if suggested != "" && suggested != name && mentionGroundedInText(suggested, cited) {
		item[nameField] = suggested
		if nameField != "name" {
			item["name"] = suggested
		}
		appendAliasPayload(item, name)
		name = suggested
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		for _, form := range row.forms {
			if mentionGroundedInText(form, cited) {
				appendAliasPayload(item, form)
			}
		}
	}
	return item
}

func inferEntityCitedChunks(item map[string]any, chunkTexts map[string]string, nameField string) []string {
	if len(chunkTexts) == 0 || item == nil {
		return nil
	}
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
	// Stable chunk order across runs.
	chunkIDs := make([]string, 0, len(chunkTexts))
	for chunkID := range chunkTexts {
		chunkIDs = append(chunkIDs, chunkID)
	}
	sort.Strings(chunkIDs)
	var picked []string
	seen := map[string]bool{}
	seenNeedle := map[string]bool{}
	for _, needle := range needles {
		if needle == "" || seenNeedle[needle] {
			continue
		}
		seenNeedle[needle] = true
		for _, chunkID := range chunkIDs {
			text := chunkTexts[chunkID]
			cid := strings.TrimSpace(chunkID)
			if cid == "" || seen[cid] {
				continue
			}
			if mentionGroundedInText(needle, text) {
				seen[cid] = true
				picked = append(picked, cid)
			}
		}
	}
	return picked
}

func adoptCitedEntityName(item map[string]any, cited, nameField string) map[string]any {
	if item == nil {
		return nil
	}
	clone := clonePayload(item)
	name := strings.TrimSpace(stringOf(clone[nameField]))
	entityType := strings.ToLower(strings.TrimSpace(stringOf(clone["type"])))
	if name == "" {
		return nil
	}
	if mentionGroundedInText(name, cited) {
		return groundAlignmentName(clone, cited, nameField)
	}
	candidates := []string{name}
	for _, alias := range rawAliases(clone["aliases"]) {
		if text := strings.TrimSpace(alias); text != "" {
			candidates = append(candidates, text)
		}
	}
	if row := alignmentRowFor(entityType, name); row != nil {
		if canonical := strings.TrimSpace(row.canonical); canonical != "" {
			candidates = append(candidates, canonical)
		}
		for _, form := range row.forms {
			if text := strings.TrimSpace(form); text != "" {
				candidates = append(candidates, text)
			}
		}
	}
	chosen := ""
	chosenLen := -1
	for _, text := range candidates {
		if text == "" || !mentionGroundedInText(text, cited) {
			continue
		}
		l := utf8.RuneCountInString(normMention(text))
		if l > chosenLen {
			chosen = text
			chosenLen = l
		}
	}
	if chosen == "" {
		return nil
	}
	if chosen != name {
		clone[nameField] = chosen
		if nameField != "name" {
			clone["name"] = chosen
		}
		appendAliasPayload(clone, name)
	}
	return groundAlignmentName(clone, cited, nameField)
}

// collapseAlignedEntities mirrors _struct_collapse_aligned_entities. The
// second return value is the number of duplicate mentions folded into
// multi-item buckets.
func collapseAlignedEntities(entities []map[string]any, chunkTexts map[string]string, nameField string) ([]map[string]any, int) {
	texts := sortedChunkTexts(chunkTexts)
	batchText := strings.Join(texts, "\n")

	type bucketKey struct {
		entityType string
		key        string
		solo       int
	}
	buckets := map[bucketKey][]map[string]any{}
	var order []bucketKey
	for idx, item := range entities {
		if item == nil {
			continue
		}
		entityType := strings.ToLower(strings.TrimSpace(stringOf(item["type"])))
		name := strings.TrimSpace(stringOf(item[nameField]))
		cited := citedText(item, chunkTexts)
		key := alignmentKey(entityType, name, cited)
		if strings.HasPrefix(key, "response_stage:响应:") {
			if alt := alignmentKey(entityType, name, batchText); alt != "" {
				key = alt
			}
		}
		var bk bucketKey
		if key != "" {
			bk = bucketKey{entityType: entityType, key: key}
		} else {
			bk = bucketKey{entityType: "solo", solo: idx}
		}
		if _, ok := buckets[bk]; !ok {
			order = append(order, bk)
		}
		buckets[bk] = append(buckets[bk], item)
	}

	var collapsed []map[string]any
	folded := 0
	for _, bk := range order {
		group := buckets[bk]
		if len(group) == 1 {
			single := clonePayload(group[0])
			if nameField != "name" {
				if v := stringOf(single[nameField]); v != "" {
					single["name"] = v
				} else if v, ok := single["name"]; ok {
					single["name"] = v
				}
			}
			canonicalizeEntityPayload(single, citedText(single, chunkTexts), batchText)
			if nameField != "name" {
				single[nameField] = single["name"]
			}
			collapsed = append(collapsed, single)
			continue
		}
		base := clonePayload(group[0])
		var idLists []any
		for _, item := range group {
			idLists = append(idLists, item["source_chunk_ids"])
		}
		base["source_chunk_ids"] = unionChunkIDs(idLists...)
		cited := citedText(base, chunkTexts)
		var names []string
		for _, item := range group {
			if n := strings.TrimSpace(stringOf(item[nameField])); n != "" {
				names = append(names, n)
			}
		}
		entityType := strings.ToLower(strings.TrimSpace(stringOf(base["type"])))
		groupPayloads := make([]map[string]any, 0, len(group))
		for _, item := range group {
			groupPayloads = append(groupPayloads, clonePayload(item))
		}
		preferred := explicitRowCanonical(entityType, names, groupPayloads)
		if preferred == "" {
			preferred = alignedCanonical(groupPayloads)
		}
		if preferred == "" {
			for _, name := range names {
				preferred = resolveAlignmentCanonical(entityType, name, stringOf(base["description"]))
				if preferred != "" {
					break
				}
			}
		}
		preferred = groundedPreferredName(preferred, names, cited)
		base[nameField] = preferred
		if nameField != "name" {
			base["name"] = preferred
		}
		base["description"] = chooseDescription(group[0], group[1:])
		base["aliases"] = []string{}
		hostKey := alignmentKey(entityType, preferred, "")
		for _, item := range group {
			oldName := strings.TrimSpace(stringOf(item[nameField]))
			if oldName != "" && oldName != preferred {
				appendAliasPayload(base, oldName)
			}
			for _, alias := range rawAliases(item["aliases"]) {
				aliasText := strings.TrimSpace(alias)
				if aliasText == "" {
					continue
				}
				aliasKey := alignmentKey(entityType, aliasText, "")
				if hostKey != "" && aliasKey != "" && hostKey != aliasKey {
					continue
				}
				appendAliasPayload(base, aliasText)
			}
		}
		canonicalizeEntityPayload(base, cited, batchText)
		if nameField != "name" {
			base[nameField] = base["name"]
		}
		collapsed = append(collapsed, base)
		folded += len(group) - 1
	}
	return collapsed, folded
}

// explicitRowCanonical selects an explicit alignment-row canonical from the
// group's names or grounded aliases. Unlike heuristic names, an explicit row
// equivalence does not require its canonical spelling to occur literally in
// the cited text.
func explicitRowCanonical(entityType string, names []string, payloads []map[string]any) string {
	entityType = strings.ToLower(strings.TrimSpace(entityType))
	for _, name := range names {
		if row := alignmentRowFor(entityType, name); row != nil {
			return strings.TrimSpace(row.canonical)
		}
	}
	for _, payload := range payloads {
		for _, alias := range rawAliases(payload["aliases"]) {
			if row := alignmentRowFor(entityType, alias); row != nil {
				return strings.TrimSpace(row.canonical)
			}
		}
	}
	return ""
}

// groundedPreferredName returns preferred when it is grounded in cited text
// (or when no citation text is available). Otherwise it picks the longest
// grounded surface name from names, keeping the canonical rename only when the
// source text actually supports it.
func groundedPreferredName(preferred string, names []string, cited string) string {
	if preferred != "" && (cited == "" || mentionGroundedInText(preferred, cited)) {
		return preferred
	}
	best := ""
	bestLen := -1
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if cited != "" && !mentionGroundedInText(name, cited) {
			continue
		}
		l := utf8.RuneCountInString(normMention(name))
		if l > bestLen {
			best = name
			bestLen = l
		}
	}
	if best != "" {
		return best
	}
	if preferred != "" {
		return preferred
	}
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	return ""
}

// dedupeEntitiesExact mirrors _struct_dedupe_entities_exact. The second return
// value counts duplicate mentions folded into an existing bucket (untyped or
// unnamed drops are not counted).
func dedupeEntitiesExact(entities []map[string]any, nameField string, chunkTexts map[string]string) ([]map[string]any, int) {
	docText := docGroundingText(chunkTexts)
	type bucketKey struct {
		entityType string
		bucketID   string
	}
	buckets := map[bucketKey]map[string]any{}
	var order []bucketKey
	folded := 0
	for _, raw := range entities {
		if raw == nil {
			continue
		}
		item := clonePayload(raw)
		entityType := strings.ToLower(strings.TrimSpace(stringOf(item["type"])))
		itemCited := citedText(item, chunkTexts)
		if nameField == "name" {
			canonicalizeEntityPayload(item, itemCited, docText)
		} else {
			name := strings.TrimSpace(stringOf(item[nameField]))
			row := alignmentRowFor(entityType, name)
			rowMatchedByName := row != nil
			if row == nil {
				for _, alias := range rawAliases(item["aliases"]) {
					if matched := alignmentRowFor(entityType, alias); matched != nil {
						row = matched
						break
					}
				}
			}
			canonical := ""
			if row != nil {
				canonical = strings.TrimSpace(row.canonical)
			} else {
				canonical = resolveAlignmentCanonical(entityType, name, stringOf(item["description"]))
			}
			grounded := itemCited == "" || mentionGroundedInText(canonical, itemCited)
			if !grounded && rowMatchedByName && docText != "" {
				// Same registered-form fallback as canonicalizeEntityPayload: a
				// name that is itself an explicit alignment form may rename on
				// document-level grounding when its cited chunk is damaged.
				grounded = mentionGroundedInText(canonical, docText)
			}
			if canonical != "" && canonical != name && grounded {
				appendAliasPayload(item, name)
				item[nameField] = canonical
				item["name"] = canonical
			}
		}
		name := strings.TrimSpace(stringOf(item[nameField]))
		norm := normMention(name)
		if entityType == "" || norm == "" {
			continue
		}
		alignKey := alignmentKey(entityType, name, stringOf(item["description"]))
		bucketID := alignKey
		if bucketID == "" {
			bucketID = "name:" + norm
		}
		key := bucketKey{entityType: entityType, bucketID: bucketID}
		host, exists := buckets[key]
		if !exists {
			buckets[key] = item
			order = append(order, key)
			continue
		}
		appendAliasPayload(host, name)
		host["source_chunk_ids"] = unionChunkIDs(host["source_chunk_ids"], item["source_chunk_ids"])
		host["description"] = chooseDescription(host, []map[string]any{item})
		for _, alias := range rawAliases(item["aliases"]) {
			appendAliasPayload(host, alias)
		}
		payloads := []map[string]any{host, item}
		preferred := alignedCanonical(payloads)
		hostName := strings.TrimSpace(stringOf(host[nameField]))
		hostCited := citedText(host, chunkTexts)
		preferred = groundedPreferredName(preferred, []string{hostName, name}, hostCited)
		if preferred != "" && preferred != hostName {
			appendAliasPayload(host, hostName)
			host[nameField] = preferred
			if nameField != "name" {
				host["name"] = preferred
			}
		}
		folded++
	}
	result := make([]map[string]any, 0, len(order))
	for _, key := range order {
		host := buckets[key]
		if nameField == "name" {
			canonicalizeEntityPayload(host, citedText(host, chunkTexts), docText)
		}
		result = append(result, host)
	}
	return result, folded
}

func sortedChunkTexts(chunkTexts map[string]string) []string {
	if len(chunkTexts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(chunkTexts))
	for id := range chunkTexts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if text := chunkTexts[id]; text != "" {
			out = append(out, text)
		}
	}
	return out
}

// docGroundingText joins every non-empty chunk text into one haystack for
// document-level grounding checks, so a name grounded anywhere in the document
// can be recognized even when the entity's own cited chunk is damaged.
func docGroundingText(chunkTexts map[string]string) string {
	return strings.Join(sortedChunkTexts(chunkTexts), "\n")
}

// mentionInText mirrors _struct_mention_in_text: normalized containment for
// names of at least two characters.
func mentionInText(name, text string) bool {
	needle := normMention(name)
	if utf8.RuneCountInString(needle) < 2 {
		return false
	}
	return strings.Contains(normMention(text), needle)
}

// mentionAny mirrors _struct_mention_any: longer mask names are hidden first.
func mentionAny(names []string, text string, mask ...string) bool {
	masked := text
	nameNorms := map[string]bool{}
	for _, name := range names {
		if norm := normMention(name); norm != "" {
			nameNorms[norm] = true
		}
	}
	maskSet := map[string]bool{}
	var maskItems []string
	for _, item := range mask {
		if item != "" && !maskSet[item] {
			maskSet[item] = true
			maskItems = append(maskItems, item)
		}
	}
	sort.SliceStable(maskItems, func(i, j int) bool {
		li := utf8.RuneCountInString(maskItems[i])
		lj := utf8.RuneCountInString(maskItems[j])
		if li != lj {
			return li > lj
		}
		return maskItems[i] < maskItems[j]
	})
	for _, longer := range maskItems {
		longerNorm := normMention(longer)
		if longerNorm == "" || nameNorms[longerNorm] {
			continue
		}
		contained := false
		for norm := range nameNorms {
			if strings.Contains(longerNorm, norm) {
				contained = true
				break
			}
		}
		if !contained {
			continue
		}
		masked = strings.ReplaceAll(masked, longer, strings.Repeat("\x00", utf8.RuneCountInString(longer)))
	}
	for _, name := range names {
		if mentionInText(name, masked) {
			return true
		}
	}
	return false
}

var reserveDescriptionRe = regexp.MustCompile(`储备\S{1,40}：\d`)
var descriptionNumberRe = regexp.MustCompile(`\d+(\.\d+)?`)

func descriptionNumbers(text string) map[string]struct{} {
	found := map[string]struct{}{}
	for _, token := range descriptionNumberRe.FindAllString(text, -1) {
		if strings.Contains(token, ".") {
			parts := strings.SplitN(token, ".", 2)
			whole, frac := parts[0], strings.TrimRight(parts[1], "0")
			if frac == "" {
				token = whole
			} else {
				token = whole + "." + frac
			}
		}
		found[token] = struct{}{}
	}
	return found
}

func payloadHasCitation(payload map[string]any) bool {
	if payload == nil {
		return false
	}
	for _, id := range rawChunkIDList(payload["source_chunk_ids"]) {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

// chooseDescription mirrors _struct_choose_description: keep a cited
// description, then append holder-specific supply counts and novel numbers.
func chooseDescription(existing map[string]any, incomingPayloads []map[string]any) string {
	existingDesc := strings.TrimSpace(stringOf(existing["description"]))
	chosen := ""
	if payloadHasCitation(existing) && existingDesc != "" {
		chosen = existingDesc
	} else {
		for _, incoming := range incomingPayloads {
			incomingDesc := strings.TrimSpace(stringOf(incoming["description"]))
			if payloadHasCitation(incoming) && incomingDesc != "" {
				chosen = incomingDesc
				break
			}
		}
		if chosen == "" {
			for _, incoming := range incomingPayloads {
				incomingDesc := strings.TrimSpace(stringOf(incoming["description"]))
				if existingDesc == "" && incomingDesc != "" {
					chosen = incomingDesc
					break
				}
			}
		}
		if chosen == "" {
			chosen = existingDesc
		}
	}
	for _, incoming := range incomingPayloads {
		incomingDesc := strings.TrimSpace(stringOf(incoming["description"]))
		if incomingDesc == "" || strings.Contains(chosen, incomingDesc) || !reserveDescriptionRe.MatchString(incomingDesc) {
			continue
		}
		chosen = strings.TrimSpace(chosen + "\n" + incomingDesc)
	}
	for _, incoming := range incomingPayloads {
		incomingDesc := strings.TrimSpace(stringOf(incoming["description"]))
		if incomingDesc == "" || strings.Contains(chosen, incomingDesc) {
			continue
		}
		incomingNumbers := descriptionNumbers(incomingDesc)
		chosenNumbers := descriptionNumbers(chosen)
		novel := false
		for n := range incomingNumbers {
			if _, ok := chosenNumbers[n]; !ok {
				novel = true
				break
			}
		}
		if !novel {
			continue
		}
		merged := strings.TrimSpace(chosen + "\n" + incomingDesc)
		if utf8.RuneCountInString(merged) > 4000 {
			continue
		}
		chosen = merged
	}
	return chosen
}

// unionAliases mirrors _struct_union_aliases: extra names first, then each
// payload's aliases, trimmed and deduplicated in first-seen order.
func unionAliases(payloads []map[string]any, extra ...string) []string {
	merged := make([]string, 0)
	seen := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		merged = append(merged, text)
	}
	for _, name := range extra {
		add(name)
	}
	for _, payload := range payloads {
		if payload == nil {
			continue
		}
		for _, alias := range rawAliases(payload["aliases"]) {
			add(alias)
		}
	}
	return merged
}

// unionChunkIDs mirrors _struct_union_chunk_ids: order-preserving union with
// strings accepted as single-element lists.
func unionChunkIDs(lists ...any) []string {
	out := make([]string, 0)
	seen := map[string]bool{}
	for _, raw := range lists {
		for _, id := range rawChunkIDList(raw) {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func isInvalidSentinel(value string) bool {
	return strings.TrimSpace(value) == "-1"
}
