package common

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

var (
	graphHTMLNewlineTag = regexp.MustCompile(`(?i)<\s*/?\s*(br|tr|p|div|li|table|h[1-6])\b[^>]*>`)
	graphHTMLTag        = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9:-]*[^>]*>`)
	graphPhoneMobile    = regexp.MustCompile(`(\+?86[-\s]?)?(1[3-9]([-\s]?[0-9]){9})`)
	graphPhoneLandline  = regexp.MustCompile(`(0[0-9]{2,3})[-\s]?([0-9]{7,8})`)
	graphMaskedPhoneOut = regexp.MustCompile(`(\+?86[-\s]?)?[0-9]{3}\*{4}[0-9]{4}|0[0-9]{2,3}-\*+[0-9]{4}`)
	graphOperationHead  = regexp.MustCompile(`(?i)operation\s*manual[^\p{Han}]*`)
	graphDocNumberLine  = regexp.MustCompile(`^.{0,24}[〔\[（(【]\s*(19|20)\d{2}\s*[〕\]）)】]\s*第?\s*\d+\s*号$`)
	graphRedHeaderLine  = regexp.MustCompile(`^[\p{Han}]{4,30}文件$`)
	graphReplyTitleLine = regexp.MustCompile(`^关于.*的批复$`)
	graphReplyBodyLine  = regexp.MustCompile(`(批复如下[:：]?$|收悉|现批复)`)
	graphBulletRunes    = "·•●▪■◆◇◦○"
	graphPhoneLabels    = []string{"联系电话", "值班电话", "联系方式", "电话", "传真", "手机", "tel", "fax"}
	graphNoiseLabels    = map[string]bool{
		"序号": true, "名称": true, "类型": true, "备注": true, "说明": true,
		"合计": true, "小计": true, "单位": true, "数量": true, "日期": true,
		"签字": true, "审核": true, "批准": true, "制表": true,
	}
)

// MaskPhoneNumbers masks phone numbers in graph descriptions so contact
// details are not persisted as extracted knowledge. Mobile numbers keep the
// first three and last four digits; landlines keep the area code and last four
// digits.
func MaskPhoneNumbers(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	text = maskPhoneMatches(text, graphPhoneMobile, func(raw string) string {
		digits := asciiDigits(raw)
		prefix := ""
		if strings.HasPrefix(strings.TrimSpace(raw), "+86") || strings.HasPrefix(strings.TrimSpace(raw), "86") {
			prefix = "+86 "
		}
		if len(digits) >= 11 {
			core := digits[len(digits)-11:]
			return prefix + core[:3] + "****" + core[7:]
		}
		return raw
	})
	text = maskPhoneMatches(text, graphPhoneLandline, func(raw string) string {
		m := graphPhoneLandline.FindStringSubmatch(raw)
		if len(m) != 3 {
			return raw
		}
		area, local := m[1], m[2]
		masked := strings.Repeat("*", len(local)-4) + local[len(local)-4:]
		return area + "-" + masked
	})
	return text
}

func maskPhoneMatches(text string, re *regexp.Regexp, replace func(string) string) string {
	matches := re.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, loc := range matches {
		start, end := loc[0], loc[1]
		if start > 0 && isASCIIDigitByte(text[start-1]) {
			continue
		}
		if end < len(text) && isASCIIDigitByte(text[end]) {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(replace(text[start:end]))
		last = end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

func isASCIIDigitByte(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func asciiDigits(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] >= '0' && value[i] <= '9' {
			b.WriteByte(value[i])
		}
	}
	return b.String()
}

// SanitizeGraphDescription normalizes a graph entity/relation description:
// strips HTML/table markup, unescapes entities, removes document header and
// approval noise, trims bullet markers and meaningless label-only lines, and
// masks phone numbers.
func SanitizeGraphDescription(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	text = graphHTMLNewlineTag.ReplaceAllString(text, "\n")
	text = graphHTMLTag.ReplaceAllString(text, " ")
	text = html.UnescapeString(text)
	text = strings.ReplaceAll(text, "\u00a0", " ")

	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = cleanGraphDescriptionLine(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func cleanGraphDescriptionLine(line string) string {
	line = strings.ReplaceAll(line, "\t", " ")
	line = strings.Join(strings.Fields(line), " ")
	line = trimGraphBullet(line)
	if line == "" {
		return ""
	}

	if strings.Contains(strings.ToLower(line), "operationmanual") ||
		strings.Contains(strings.ToLower(line), "operation manual") {
		line = graphOperationHead.ReplaceAllString(line, " ")
		line = strings.Join(strings.Fields(line), " ")
		line = trimGraphBullet(line)
		if line == "" {
			return ""
		}
	}
	if isGraphHeaderNoise(line) {
		return ""
	}
	line = MaskPhoneNumbers(line)
	if isGraphPhoneOnlyLine(line) || isGraphLabelOnlyLine(line) {
		return ""
	}
	if !hasGraphContentRune(line) {
		return ""
	}
	return line
}

func trimGraphBullet(line string) string {
	line = strings.TrimSpace(line)
	for line != "" {
		r := []rune(line)[0]
		if strings.ContainsRune(graphBulletRunes, r) {
			line = strings.TrimSpace(string([]rune(line)[1:]))
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			line = strings.TrimSpace(line[2:])
			continue
		}
		break
	}
	return line
}

func isGraphHeaderNoise(line string) bool {
	if graphDocNumberLine.MatchString(line) || graphRedHeaderLine.MatchString(line) {
		return true
	}
	if graphReplyTitleLine.MatchString(line) || graphReplyBodyLine.MatchString(line) {
		return true
	}
	if hasHanRune(line) {
		return false
	}
	letters := 0
	lower := false
	for _, r := range line {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsLower(r) {
				lower = true
			}
		}
	}
	return letters >= 4 && !lower
}

func isGraphPhoneOnlyLine(line string) bool {
	rest := graphMaskedPhoneOut.ReplaceAllString(line, " ")
	lower := strings.ToLower(rest)
	for _, label := range graphPhoneLabels {
		lower = strings.ReplaceAll(lower, strings.ToLower(label), " ")
	}
	return !hasGraphContentRune(lower)
}

func isGraphLabelOnlyLine(line string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(line), ":：")
	if graphNoiseLabels[trimmed] {
		return true
	}
	return false
}

func hasGraphContentRune(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

func hasHanRune(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
