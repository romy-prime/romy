package intake

import (
	"strings"
	"unicode"
)

// DetectNonEnglishLanguage inspects extracted document prose (ignoring code
// blocks) to identify non-English documents that benefit from Romy's automatic
// English translation 2nd pass.
func DetectNonEnglishLanguage(text string) (lang string, nonEnglish bool) {
	prose := stripCodeBlocksForLang(text)
	if len(prose) < 40 {
		return "English", false
	}

	var totalLetters, han, kana, hangul, cyrillic, arabic, devanagari int
	runesChecked := 0
	for _, r := range prose {
		runesChecked++
		if runesChecked > 6000 {
			break
		}
		if !unicode.IsLetter(r) {
			continue
		}
		totalLetters++
		switch {
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.Is(unicode.Arabic, r):
			arabic++
		case unicode.Is(unicode.Devanagari, r):
			devanagari++
		}
	}
	if totalLetters < 20 {
		return "English", false
	}

	if kana >= 10 && float64(kana+han)/float64(totalLetters) >= 0.08 {
		return "Japanese", true
	}
	if hangul >= 12 && float64(hangul)/float64(totalLetters) >= 0.08 {
		return "Korean", true
	}
	if han >= 16 && float64(han)/float64(totalLetters) >= 0.08 {
		return "Chinese", true
	}
	if cyrillic >= 18 && float64(cyrillic)/float64(totalLetters) >= 0.12 {
		return "Russian", true
	}
	if arabic >= 18 && float64(arabic)/float64(totalLetters) >= 0.12 {
		return "Arabic", true
	}
	if devanagari >= 18 && float64(devanagari)/float64(totalLetters) >= 0.12 {
		return "Hindi", true
	}

	// Latin-script European language detection using high-signal stopwords.
	words := extractLowerWords(prose, 400)
	if len(words) < 18 {
		return "English", false
	}
	en := countWordHits(words, map[string]bool{
		"the": true, "and": true, "that": true, "this": true, "with": true,
		"from": true, "have": true, "which": true, "will": true, "into": true,
		"your": true, "should": true, "when": true, "where": true, "between": true,
	})
	candidates := []struct {
		name  string
		stops map[string]bool
	}{
		{"French", map[string]bool{
			"les": true, "des": true, "une": true, "pour": true, "avec": true,
			"dans": true, "est": true, "sont": true, "nous": true, "vous": true,
			"cette": true, "mais": true, "aussi": true, "comme": true, "plus": true,
		}},
		{"German", map[string]bool{
			"der": true, "die": true, "das": true, "und": true, "nicht": true,
			"ist": true, "sind": true, "mit": true, "für": true, "eine": true,
			"einen": true, "werden": true, "oder": true, "durch": true, "auch": true,
		}},
		{"Spanish", map[string]bool{
			"los": true, "las": true, "una": true, "para": true, "con": true,
			"por": true, "que": true, "del": true, "como": true, "pero": true,
			"esta": true, "este": true, "son": true, "más": true, "sobre": true,
		}},
		{"Italian", map[string]bool{
			"gli": true, "della": true, "delle": true, "degli": true, "che": true,
			"per": true, "con": true, "una": true, "non": true, "sono": true,
			"questo": true, "questa": true, "anche": true, "come": true, "nel": true,
		}},
		{"Portuguese", map[string]bool{
			"para": true, "com": true, "uma": true, "não": true, "que": true,
			"dos": true, "das": true, "pelo": true, "pela": true, "como": true,
			"mais": true, "este": true, "esta": true, "são": true, "sobre": true,
		}},
	}
	bestLang := ""
	bestHits := 0
	for _, c := range candidates {
		h := countWordHits(words, c.stops)
		if h > bestHits {
			bestHits = h
			bestLang = c.name
		}
	}
	if bestHits >= 6 && float64(bestHits) >= float64(en)*1.5+2 {
		return bestLang, true
	}
	return "English", false
}

// SplitMarkdownForTranslation splits a foreign document cleanly on paragraph
// boundaries into bounded chunks suitable for local LLM translation.
func SplitMarkdownForTranslation(content string, maxChunkChars, maxTotalChars int) []string {
	if maxChunkChars <= 200 {
		maxChunkChars = 2800
	}
	if maxTotalChars <= 0 {
		maxTotalChars = 16000
	}
	runes := []rune(strings.TrimSpace(content))
	if len(runes) == 0 {
		return nil
	}
	if len(runes) > maxTotalChars {
		content = string(runes[:maxTotalChars])
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var chunks []string
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			chunks = append(chunks, t)
		}
		cur.Reset()
	}
	for _, ln := range lines {
		if cur.Len() > 0 && cur.Len()+len(ln)+1 > maxChunkChars {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(ln)
	}
	flush()
	return chunks
}

func stripCodeBlocksForLang(text string) string {
	var b strings.Builder
	inFence := false
	for _, ln := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "```") {
			inFence = !inFence
			continue
		}
		if !inFence {
			b.WriteString(ln)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func extractLowerWords(text string, limit int) []string {
	var out []string
	var cur strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) {
			cur.WriteRune(unicode.ToLower(r))
		} else if cur.Len() > 0 {
			w := cur.String()
			cur.Reset()
			if len([]rune(w)) >= 2 {
				out = append(out, w)
				if len(out) >= limit {
					return out
				}
			}
		}
	}
	if cur.Len() > 0 && len(out) < limit {
		w := cur.String()
		if len([]rune(w)) >= 2 {
			out = append(out, w)
		}
	}
	return out
}

func countWordHits(words []string, set map[string]bool) int {
	n := 0
	for _, w := range words {
		if set[w] {
			n++
		}
	}
	return n
}
