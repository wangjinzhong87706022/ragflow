package knowledge_compile

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode"

	enginetypes "ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
)

// structureAliasGroup isolates alias unions by producing template and compile
// kind, matching the dataset-level bucket identity.
type structureAliasGroup struct {
	template string
	ckwd     string
}

type structureAliasNode struct {
	key          string
	displays     map[string]int
	rawForms     map[string]bool
	primaryCount int
	types        map[string]int
	hints        map[string]int
	softAliases  map[string]string // alias key -> display
	order        int
}

type structureAliasState struct {
	parent map[string]string
	nodes  map[string]*structureAliasNode
	next   int
}

func newStructureAliasState() *structureAliasState {
	return &structureAliasState{parent: map[string]string{}, nodes: map[string]*structureAliasNode{}}
}

func (s *structureAliasState) find(key string) string {
	if _, ok := s.parent[key]; !ok {
		s.parent[key] = key
	}
	root := key
	for s.parent[root] != root {
		root = s.parent[root]
	}
	for key != root {
		next := s.parent[key]
		s.parent[key] = root
		key = next
	}
	return root
}

func (s *structureAliasState) union(a, b string) {
	if a == "" || b == "" || a == b {
		return
	}
	ra, rb := s.find(a), s.find(b)
	if ra == rb {
		return
	}
	// Deterministic root: lexicographically smaller key wins. Canonical
	// selection happens after all unions, so the root is only an internal id.
	if ra < rb {
		s.parent[rb] = ra
	} else {
		s.parent[ra] = rb
	}
}

func (s *structureAliasState) node(key string) *structureAliasNode {
	if existing := s.nodes[key]; existing != nil {
		return existing
	}
	node := &structureAliasNode{
		key:         key,
		displays:    map[string]int{},
		rawForms:    map[string]bool{},
		types:       map[string]int{},
		hints:       map[string]int{},
		softAliases: map[string]string{},
		order:       s.next,
	}
	s.next++
	s.parent[key] = key
	s.nodes[key] = node
	return node
}

func structureIsPersonType(typ string) bool {
	return strings.EqualFold(strings.TrimSpace(typ), "person")
}

func structureCompactName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
}

func structureEntityLookupKey(name string, person bool) string {
	if person {
		return normalizedStructureEntityName(structureCompactName(name))
	}
	return normalizedStructureEntityName(name)
}

func structureAliasLookupKeys(name string) []string {
	out := make([]string, 0, 2)
	if key := normalizedStructureEntityName(name); key != "" {
		out = append(out, key)
	}
	if key := normalizedStructureEntityName(structureCompactName(name)); key != "" && !containsString(out, key) {
		out = append(out, key)
	}
	return out
}

func isGenericStructureAlias(name string) bool {
	key := normalizedStructureEntityName(structureCompactName(name))
	switch key {
	case "中心", "水库", "大坝", "管理站", "指挥部", "领导小组", "抢险队",
		"雨量站", "闸门", "泄水洞", "办公室", "专家组", "指挥机构",
		"成员", "组长", "队长", "站长", "科长", "主任":
		return true
	}
	return false
}

// structureAliasResolver maps every grounded surface form observed in entity
// products to the component canonical name selected for the dataset merge.
type structureAliasResolver struct {
	canonical map[structureAliasGroup]map[string]string
	forms     map[structureAliasGroup]map[string][]string
}

func (r *structureAliasResolver) canonicalName(group structureAliasGroup, name string) string {
	if r == nil || strings.TrimSpace(name) == "" {
		return ""
	}
	table := r.canonical[group]
	if table == nil {
		return ""
	}
	for _, key := range structureAliasLookupKeys(name) {
		if canonical := table[key]; canonical != "" {
			return canonical
		}
	}
	return ""
}

func (r *structureAliasResolver) aliases(group structureAliasGroup, canonicalName string) []string {
	if r == nil {
		return nil
	}
	table := r.forms[group]
	if table == nil {
		return nil
	}
	canonicalKey := normalizedStructureEntityName(canonicalName)
	if canonicalKey == "" {
		return nil
	}
	return append([]string(nil), table[canonicalKey]...)
}

type structureAliasComponent struct {
	root         string
	nodes        []*structureAliasNode
	displays     map[string]int
	rawForms     map[string]bool
	primaryCount int
	types        map[string]int
	hints        map[string]int
	softAliases  map[string]string
	order        int
}

type structureAliasComponentInfo struct {
	root      string
	canonical string
	person    bool
	hinted    bool
	freq      int
	order     int
}

func buildStructureAliasResolver(products []kccommon.Product, normalizationFor func(string) NormalizationConfig) *structureAliasResolver {
	stateByGroup := map[structureAliasGroup]*structureAliasState{}
	stateFor := func(group structureAliasGroup) *structureAliasState {
		state := stateByGroup[group]
		if state == nil {
			state = newStructureAliasState()
			stateByGroup[group] = state
		}
		return state
	}

	for _, p := range products {
		if p.Variant != kccommon.VariantStructure && p.Variant != kccommon.VariantMindmap {
			continue
		}
		payload := map[string]any{}
		if strings.TrimSpace(p.Content) != "" {
			_ = json.Unmarshal([]byte(p.Content), &payload)
		}
		from := kccommon.MetaString(p.Meta, "from")
		to := kccommon.MetaString(p.Meta, "to")
		kind := kccommon.MetaString(p.Meta, "kind")
		if kind == "relation" || from != "" || to != "" {
			continue
		}
		rawName := strings.TrimSpace(kccommon.MetaString(p.Meta, "name"))
		if rawName == "" {
			rawName = strings.TrimSpace(kccommon.MetaString(payload, "name"))
		}
		if rawName == "" {
			continue
		}
		typ := kccommon.MetaString(p.Meta, "entity_type")
		if typ == "" {
			typ = kccommon.MetaString(p.Meta, "type")
		}
		if typ == "" {
			typ = kccommon.MetaString(payload, "type")
		}
		norm := normalizationFor(p.TemplateID)
		normName := norm.CanonicalEntityName(rawName)
		if normName == "" {
			normName = rawName
		}
		typ = norm.PreferredType(normName, typ)
		person := structureIsPersonType(typ)
		primaryDisplay := normName
		if person {
			primaryDisplay = structureCompactName(primaryDisplay)
		}
		primaryKey := structureEntityLookupKey(primaryDisplay, person)
		if primaryKey == "" {
			continue
		}

		ckwd := ""
		// Caller sets p.Kind / Meta compile_kwd consistently with the bucket loop.
		ckwd = enginetypes.CanonicalCompilationKind(kccommon.FirstNonEmpty(p.Kind, kccommon.MetaString(p.Meta, "compile_kwd")))
		if ckwd == "" {
			ckwd = compileKwdForVariant(p.Variant)
		}
		group := structureAliasGroup{
			template: structureTemplateIdentity(p.TemplateID, p.Kind),
			ckwd:     ckwd,
		}
		state := stateFor(group)

		rawAliases := append([]string{}, structurePayloadAliases(payload)...)
		if olds := kccommon.MetaStringSlice(p.Meta, "aliases"); len(olds) > 0 {
			rawAliases = append(rawAliases, olds...)
		}
		if old := kccommon.MetaString(payload, "normalized_from"); old != "" {
			rawAliases = append(rawAliases, old)
		}
		if old := kccommon.MetaString(p.Meta, "normalized_from"); old != "" {
			rawAliases = append(rawAliases, old)
		}

		allNamesForAlignment := []string{rawName, normName, primaryDisplay}
		candidateAliases := make([]string, 0, len(rawAliases))
		for _, alias := range rawAliases {
			alias = strings.TrimSpace(alias)
			if alias == "" {
				continue
			}
			normAlias := norm.CanonicalEntityName(alias)
			if normAlias == "" {
				normAlias = alias
			}
			if person {
				normAlias = structureCompactName(normAlias)
			}
			if normAlias == "" {
				continue
			}
			candidateAliases = append(candidateAliases, alias)
			allNamesForAlignment = append(allNamesForAlignment, alias, normAlias)
		}
		alignmentCanonical := strings.TrimSpace(structure.AlignmentCanonical(typ, allNamesForAlignment...))
		if alignmentCanonical != "" {
			if person {
				alignmentCanonical = structureCompactName(alignmentCanonical)
			}
		}

		primaryNode := state.node(primaryKey)
		primaryNode.displays[primaryDisplay]++
		primaryNode.rawForms[rawName] = true
		primaryNode.rawForms[normName] = true
		primaryNode.primaryCount++
		if typ != "" {
			primaryNode.types[typ]++
		}

		if alignmentCanonical != "" {
			hintKey := structureEntityLookupKey(alignmentCanonical, person)
			if hintKey != "" {
				hintNode := state.node(hintKey)
				hintNode.displays[alignmentCanonical]++
				hintNode.rawForms[alignmentCanonical] = true
				hintNode.hints[alignmentCanonical]++
				if !isGenericStructureAlias(alignmentCanonical) {
					state.union(primaryKey, hintKey)
				} else {
					primaryNode.softAliases[hintKey] = alignmentCanonical
				}
			}
		}

		seenAlias := map[string]bool{}
		for _, alias := range candidateAliases {
			if seenAlias[alias] {
				continue
			}
			seenAlias[alias] = true
			normAlias := norm.CanonicalEntityName(alias)
			if normAlias == "" {
				normAlias = alias
			}
			if person {
				normAlias = structureCompactName(normAlias)
			}
			aliasKey := structureEntityLookupKey(normAlias, person)
			if aliasKey == "" || aliasKey == primaryKey {
				primaryNode.rawForms[alias] = true
				continue
			}
			if isGenericStructureAlias(normAlias) {
				primaryNode.rawForms[alias] = true
				primaryNode.softAliases[aliasKey] = alias
				continue
			}
			aliasNode := state.node(aliasKey)
			aliasNode.displays[normAlias]++
			aliasNode.rawForms[alias] = true
			aliasNode.rawForms[normAlias] = true
			state.union(primaryKey, aliasKey)
		}
	}

	resolver := &structureAliasResolver{
		canonical: map[structureAliasGroup]map[string]string{},
		forms:     map[structureAliasGroup]map[string][]string{},
	}
	for group, state := range stateByGroup {
		components := collectStructureAliasComponents(state)
		mergeStructurePersonTypoComponents(state, components, normalizationFor, group)
		components = collectStructureAliasComponents(state)

		canonicalTable := map[string]string{}
		formTable := map[string][]string{}
		aliasCandidates := map[string]map[string]string{}
		for _, component := range components {
			canonical := selectStructureAliasCanonical(component)
			if canonical == "" {
				continue
			}
			canonicalKey := normalizedStructureEntityName(canonical)
			forms := collectStructureAliasForms(component, canonical)
			formTable[canonicalKey] = forms
			for _, node := range component.nodes {
				if table := aliasCandidates[node.key]; table == nil {
					aliasCandidates[node.key] = map[string]string{canonical: canonical}
				} else {
					table[canonical] = canonical
				}
				for aliasKey, display := range node.softAliases {
					if table := aliasCandidates[aliasKey]; table == nil {
						aliasCandidates[aliasKey] = map[string]string{canonical: display}
					} else {
						table[canonical] = display
					}
				}
			}
			for _, key := range structureAliasLookupKeys(canonical) {
				canonicalTable[key] = canonical
			}
			for _, form := range forms {
				for _, key := range structureAliasLookupKeys(form) {
					canonicalTable[key] = canonical
				}
			}
		}
		for key, candidates := range aliasCandidates {
			if len(candidates) != 1 {
				continue
			}
			canonical := ""
			for _, value := range candidates {
				canonical = value
			}
			if canonical != "" {
				canonicalTable[key] = canonical
			}
		}
		resolver.canonical[group] = canonicalTable
		resolver.forms[group] = formTable
	}
	return resolver
}

func collectStructureAliasComponents(state *structureAliasState) []*structureAliasComponent {
	byRoot := map[string]*structureAliasComponent{}
	var roots []string
	for _, node := range state.nodes {
		root := state.find(node.key)
		component := byRoot[root]
		if component == nil {
			component = &structureAliasComponent{
				root:        root,
				displays:    map[string]int{},
				rawForms:    map[string]bool{},
				types:       map[string]int{},
				hints:       map[string]int{},
				softAliases: map[string]string{},
				order:       node.order,
			}
			byRoot[root] = component
			roots = append(roots, root)
		}
		component.nodes = append(component.nodes, node)
		if node.order < component.order {
			component.order = node.order
		}
		component.primaryCount += node.primaryCount
		for display, count := range node.displays {
			component.displays[display] += count
		}
		for raw := range node.rawForms {
			component.rawForms[raw] = true
		}
		for typ, count := range node.types {
			component.types[typ] += count
		}
		for hint, count := range node.hints {
			component.hints[hint] += count
		}
		for aliasKey, display := range node.softAliases {
			component.softAliases[aliasKey] = display
		}
	}
	sort.Slice(roots, func(i, j int) bool {
		return byRoot[roots[i]].order < byRoot[roots[j]].order
	})
	out := make([]*structureAliasComponent, 0, len(roots))
	for _, root := range roots {
		out = append(out, byRoot[root])
	}
	return out
}

func selectStructureAliasCanonical(component *structureAliasComponent) string {
	if component == nil {
		return ""
	}
	if len(component.hints) > 0 {
		type hintCount struct {
			name  string
			count int
		}
		hints := make([]hintCount, 0, len(component.hints))
		for name, count := range component.hints {
			if strings.TrimSpace(name) != "" {
				hints = append(hints, hintCount{name: name, count: count})
			}
		}
		sort.Slice(hints, func(i, j int) bool {
			if hints[i].count != hints[j].count {
				return hints[i].count > hints[j].count
			}
			return hints[i].name < hints[j].name
		})
		if len(hints) > 0 {
			return hints[0].name
		}
	}
	if component.primaryCount > 0 {
		type candidate struct {
			name  string
			count int
			order int
		}
		var candidates []candidate
		for _, node := range component.nodes {
			if node.primaryCount == 0 {
				continue
			}
			best := ""
			bestCount := -1
			for display, count := range node.displays {
				if count > bestCount || (count == bestCount && (best == "" || display < best)) {
					best = display
					bestCount = count
				}
			}
			if best != "" {
				candidates = append(candidates, candidate{name: best, count: node.primaryCount, order: node.order})
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].count != candidates[j].count {
				return candidates[i].count > candidates[j].count
			}
			if len([]rune(candidates[i].name)) != len([]rune(candidates[j].name)) {
				return len([]rune(candidates[i].name)) > len([]rune(candidates[j].name))
			}
			if candidates[i].order != candidates[j].order {
				return candidates[i].order < candidates[j].order
			}
			return candidates[i].name < candidates[j].name
		})
		if len(candidates) > 0 {
			return candidates[0].name
		}
	}
	// Alias-only component: deterministic pick from observed displays.
	var displays []string
	for display := range component.displays {
		if strings.TrimSpace(display) != "" {
			displays = append(displays, display)
		}
	}
	sort.Strings(displays)
	if len(displays) > 0 {
		return displays[0]
	}
	return ""
}

func collectStructureAliasForms(component *structureAliasComponent, canonical string) []string {
	if component == nil {
		return nil
	}
	canonicalCompactKey := normalizedStructureEntityName(structureCompactName(canonical))
	seen := map[string]bool{}
	var forms []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		if normalizedStructureEntityName(structureCompactName(value)) == canonicalCompactKey {
			return
		}
		if seen[value] {
			return
		}
		seen[value] = true
		forms = append(forms, value)
	}
	for _, node := range component.nodes {
		for display := range node.displays {
			add(display)
		}
		for raw := range node.rawForms {
			add(raw)
		}
		for _, display := range node.softAliases {
			add(display)
		}
	}
	for raw := range component.rawForms {
		add(raw)
	}
	for _, display := range component.softAliases {
		add(display)
	}
	sort.Strings(forms)
	return forms
}

func structurePersonComponentInfo(component *structureAliasComponent) structureAliasComponentInfo {
	info := structureAliasComponentInfo{
		root:      component.root,
		canonical: selectStructureAliasCanonical(component),
		freq:      component.primaryCount,
		order:     component.order,
	}
	personCount := 0
	otherCount := 0
	for typ, count := range component.types {
		if structureIsPersonType(typ) {
			personCount += count
		} else {
			otherCount += count
		}
	}
	info.person = personCount > 0 && personCount >= otherCount
	info.hinted = len(component.hints) > 0
	return info
}

func mergeStructurePersonTypoComponents(state *structureAliasState, components []*structureAliasComponent, normalizationFor func(string) NormalizationConfig, group structureAliasGroup) {
	if len(components) < 2 {
		return
	}
	infos := make([]structureAliasComponentInfo, 0, len(components))
	for _, component := range components {
		info := structurePersonComponentInfo(component)
		if info.person && info.canonical != "" && info.freq > 0 {
			infos = append(infos, info)
		}
	}
	if len(infos) < 2 {
		return
	}
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].freq != infos[j].freq {
			return infos[i].freq > infos[j].freq
		}
		if len([]rune(infos[i].canonical)) != len([]rune(infos[j].canonical)) {
			return len([]rune(infos[i].canonical)) > len([]rune(infos[j].canonical))
		}
		if infos[i].order != infos[j].order {
			return infos[i].order < infos[j].order
		}
		return infos[i].canonical < infos[j].canonical
	})
	for i := 1; i < len(infos); i++ {
		low := infos[i]
		if low.hinted {
			continue
		}
		// _ = normalizationFor // typo merging is intentionally name-only; keep
		// the signature scoped to the merge pipeline while no template-specific
		// rule is needed yet.
		best := -1
		for j := 0; j < i; j++ {
			high := infos[j]
			if high.freq <= low.freq || !high.person {
				continue
			}
			if !structurePersonNamesLookLikeVariant(low.canonical, high.canonical, low.freq) {
				continue
			}
			best = j
			break
		}
		if best >= 0 {
			state.union(low.root, infos[best].root)
		}
	}
	_ = normalizationFor
}

func structurePersonNamesLookLikeVariant(low, high string, lowFreq int) bool {
	low = normalizedStructureEntityName(structureCompactName(low))
	high = normalizedStructureEntityName(structureCompactName(high))
	if low == "" || high == "" || low == high {
		return false
	}
	lowRunes := []rune(low)
	highRunes := []rune(high)
	if len(lowRunes) < 2 || len(highRunes) < 2 {
		return false
	}
	// A short or prefixed/suffixed OCR variant of a full name: 绥鹏 -> 叶绥鹏,
	// 宁同永锋 -> 同永锋, 纪李建邦 -> 李建邦. Require a strict frequency gap so
	// two real names with equal support stay separate.
	if lowFreq <= 2 {
		if strings.Contains(high, low) || strings.Contains(low, high) {
			short, long := lowRunes, highRunes
			if len(lowRunes) > len(highRunes) {
				short, long = highRunes, lowRunes
			}
			if len(short) >= 2 && len(long)-len(short) <= 2 {
				return true
			}
		}
	}
	// Single-observation substitution typo on a 3+ rune name with high
	// character overlap (政党焕 -> 党焕宁).
	if lowFreq == 1 && len(lowRunes) == len(highRunes) && len(lowRunes) >= 3 {
		if longestCommonSubsequenceRunes(lowRunes, highRunes) >= len(lowRunes)-1 {
			return true
		}
	}
	return false
}

func longestCommonSubsequenceRunes(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
		for j := range cur {
			cur[j] = 0
		}
	}
	return prev[len(b)]
}
