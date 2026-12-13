package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kljensen/snowball/english"
	"golang.org/x/net/html"
)

var openQuestionLead = regexp.MustCompile(`(?i)^(?:(?:explain|describe)(?: to me)?(?: how| why)?|(?:what happens|how come)(?: if| when)?|(?:why|how|what|who|which|when|where)(?: does| do| did| can| could| would| should| is| are| was| were)?)(?:\s+|$)`)
var openFiller = regexp.MustCompile(`^(?:make|keep|get|happen|work|thing|cause|really|actually|it|they|them|my|your|i|we|you|could|would|will|does|did|can|how|why|what|when|which|where|who|than|if|of|be|for|about|with|usually|not|don|doesn|isn|aren|won|didn|one|two|three|some)$`)
var openExplanation = regexp.MustCompile(`(?i)\b(?:because|due to|caus(?:e[sd]?|ing)|results? (?:in|from)|leads? to|produces?|releases?|forms?|allows?|converts?|generates?|supplies?|powers?|is used (?:in|to|for)|through|by (?:a |the )?\w+ing|when|if)\b`)
var openMechanism = regexp.MustCompile(`(?i)\b(?:because|due to|caused by|results? (?:in|from)|leads? to|the result of|by (?:a |the )?\w+ing|(?:air|gas|liquid|heat|energy) is released)\b`)
var openComparison = regexp.MustCompile(`(?i)\b(?:than|compared (?:to|with))\s+(.+)$`)
var dependentOpening = regexp.MustCompile(`(?i)^(?:this|these|those|that|it|as long as|because of this|for this reason)\b`)
var mediaDescription = regexp.MustCompile(`(?i)\b(?:studio album|television episode|fictional character|feature film|single by|book of the trilogy)\b`)
var mediaQuestion = regexp.MustCompile(`(?i)\b(?:album|episode|character|film|song|novel|book|trilogy)\b`)

//go:embed assets/passage-ranker/word-variants.tsv
var wordVariantData string

var wordVariants = func() map[string]string {
	data := make(map[string]string)
	for row := range strings.SplitSeq(wordVariantData, "\n") {
		fields := strings.Fields(row)
		if len(fields) >= 2 {
			data[fields[0]] = fields[1]
		}
	}
	return data
}()

func focusedOpenSearch(keywords []string) string {
	focus := append([]string(nil), keywords[:min(3, len(keywords))]...)
	for i := 1; i < len(focus); i++ {
		if variant := wordVariants[focus[i]]; variant != "" {
			return strings.Join(append(focus[:i], variant), " ")
		}
	}
	return strings.Join(focus[:min(2, len(focus))], " ")
}

func openKeywords(text string) []string {
	seen := make(map[string]bool)
	var terms []string
	for _, term := range evidenceTerms(text) {
		if len(term) < 2 || openFiller.MatchString(stemQuestionWord(term)) || seen[term] {
			continue
		}
		seen[term] = true
		terms = append(terms, term)
	}
	return terms
}

func openQuestionTerms(text string) []string {
	words := openKeywords(text)
	seen := make(map[string]bool)
	terms := words[:0]
	for _, word := range words {
		stem := english.Stem(stemQuestionWord(word), false)
		if !seen[stem] {
			seen[stem] = true
			terms = append(terms, stem)
		}
	}
	return terms
}

type openPassage struct {
	text  string
	score int
	intro bool
}

func openTermSet(text string) map[string]bool {
	set := evidenceTermSet(text)
	for _, term := range openQuestionTerms(text) {
		set[term] = true
	}
	for _, word := range factWords(text) {
		if variant := wordVariants[word]; variant != "" {
			set[english.Stem(variant, false)] = true
		}
	}
	return set
}

func scoreOpenPassage(root *html.Node, title string, terms, required []string, explain bool) openPassage {
	passages := rankOpenPassages(root, title, terms, required, explain)
	if len(passages) == 0 {
		return openPassage{}
	}
	return passages[0]
}

func rankOpenPassages(root *html.Node, title string, terms, required []string, explain bool) []openPassage {
	if root == nil || firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "disambigbox" }) != nil {
		return nil
	}
	var best []openPassage
	if explain {
		body := firstNode(root, func(n *html.Node) bool { return hasClass(n, "mw-parser-output") })
		if body != nil {
			lead := firstNode(body, func(n *html.Node) bool { return isTag(n, "p") && len(nodeText(n)) >= 50 })
			if lead != nil && mediaDescription.MatchString(nodeText(lead)) && !mediaQuestion.MatchString(title) {
				return nil
			}
		}
	}
	titleTerms := openTermSet(title)
	topicTitle := titleTerms[terms[0]]
	position := 0
	var introduction []openPassage
	walk(root, func(n *html.Node) bool {
		if isTag(n, "table") || isTag(n, "aside") || isTag(n, "nav") || isTag(n, "footer") || hasClass(n, "hatnote") || hasClass(n, "reflist") {
			return false
		}
		if !isTag(n, "p") {
			return true
		}
		position++
		parts := strings.Split(sentenceBreak.ReplaceAllString(nodeText(n), "$1\n$2"), "\n")
		for i, line := range parts {
			if len(line) < 35 || len(line) > 400 || !strings.ContainsAny(line[len(line)-1:], ".!?") {
				continue
			}
			// Adjacent sentences can resolve pronouns and add the explanation.
			for _, passage := range appendOpenContext(line, parts, i) {
				set := openTermSet(passage)
				if !set[terms[0]] && !titleTerms[terms[0]] {
					continue
				}
				complete := true
				for _, term := range required {
					if !set[term] && !titleTerms[term] {
						complete = false
						break
					}
				}
				if !complete {
					continue
				}
				if mediaDescription.MatchString(passage) && !mediaQuestion.MatchString(strings.Join(terms, " ")) {
					continue
				}
				matches, contextMatches := 0, 0
				for _, term := range terms {
					if set[term] {
						matches++
					} else if titleTerms[term] {
						contextMatches++
					}
				}
				score := 12*matches + 3*contextMatches - len(passage)/75 + max(0, 8-position)
				if dependentOpening.MatchString(passage) {
					score -= 14
				}
				if explain {
					mechanism := openMechanism.MatchString(passage)
					if !openExplanation.MatchString(passage) && matches < len(terms)-1 {
						continue
					}
					score += 7
					if mechanism {
						score += 10
					}
				}
				if matches < 2 || (matches+contextMatches)*3 < len(terms)*2 {
					// The lead of a focused article may use a different term for
					// the same concept. Give the semantic ranker a limited look.
					if topicTitle && position <= 8 && openExplanation.MatchString(passage) && !dependentOpening.MatchString(passage) {
						introduction = append(introduction, openPassage{passage, score, true})
					}
					continue
				}
				if len(best) < 3 || score > best[len(best)-1].score {
					best = append(best, openPassage{passage, score, false})
					sort.SliceStable(best, func(i, j int) bool { return best[i].score > best[j].score })
					best = best[:min(3, len(best))]
				}
			}
		}
		return false
	})
	sort.SliceStable(introduction, func(i, j int) bool { return introduction[i].score > introduction[j].score })
	return append(best, introduction[:min(2, len(introduction))]...)
}

func appendOpenContext(line string, parts []string, i int) []string {
	if i+1 < len(parts) && len(line)+len(parts[i+1]) <= 390 && strings.HasSuffix(parts[i+1], ".") {
		return []string{line, line + " " + parts[i+1]}
	}
	return []string{line}
}

type openCandidate struct {
	openPassage
	title, citation string
}

func lookupOpenWiki(ctx context.Context, words string) []pageHit {
	query := url.Values{"q": {words}, "limit": {"5"}}
	raw, err := webGet(ctx, "https://en.wikipedia.org/w/rest.php/v1/search/page?"+query.Encode(), 30<<10)
	var response struct {
		Pages []struct {
			Key, Title   string
			MatchedTitle string `json:"matched_title"`
		} `json:"pages"`
	}
	if err != nil || json.Unmarshal(raw, &response) != nil {
		hits, _ := wikiSearch(ctx, words)
		return hits
	}
	var hits []pageHit
	for _, page := range response.Pages {
		if page.Key == "" || page.Title == "" || strings.Contains(page.Key, ":") ||
			strings.HasSuffix(page.Title, " (disambiguation)") || strings.HasPrefix(page.Title, "List of ") {
			continue
		}
		hits = append(hits, pageHit{"/wiki/" + url.PathEscape(page.Key), page.Title, page.MatchedTitle})
	}
	return hits
}

var peripheralTitle = regexp.MustCompile(`(?i)\b(?:emoji|internet challenge|television episode|meme|ice challenge|novel|album|film)\b`)

func openTitleAllowed(title, question string) bool {
	for _, qualifier := range peripheralTitle.FindAllString(strings.ToLower(title), -1) {
		if !strings.Contains(strings.ToLower(question), qualifier) {
			return false
		}
	}
	return true
}

func selectOpenCandidate(question string, candidates []openCandidate, explain bool) openCandidate {
	if os.Getenv("TV_APP") != "1" {
		return candidates[0]
	}
	passages := []string{question}
	var shortlist []openCandidate
	perTitle, seen := map[string]int{}, map[string]bool{}
	for round := 0; round < 3 && len(shortlist) < 9; round++ {
		for _, candidate := range candidates {
			if seen[candidate.text] || perTitle[candidate.title] >= round+1 || (round == 0 && candidate.intro) || (round == 1 && !candidate.intro) {
				continue
			}
			seen[candidate.text] = true
			perTitle[candidate.title]++
			passages = append(passages, candidate.title+". "+candidate.text)
			shortlist = append(shortlist, candidate)
			if len(shortlist) == 9 {
				break
			}
		}
	}
	payload, _ := json.Marshal(passages)
	result, err := exchange("rank:" + base64.StdEncoding.EncodeToString(payload))
	data, ok := strings.CutPrefix(result, "rank:")
	var probabilities []float64
	if err != nil || !ok || json.Unmarshal([]byte(data), &probabilities) != nil || len(probabilities) != len(shortlist) {
		if explain && !openMechanism.MatchString(candidates[0].text) {
			return openCandidate{}
		}
		return candidates[0]
	}
	threshold := 1.0
	if explain {
		threshold = 3.5
	}
	var best openCandidate
	bestScore := -100.0
	for i, probability := range probabilities {
		if probability < threshold {
			continue
		}
		candidate := shortlist[i]
		score := probability + float64(candidate.score)*0.025
		if explain && !openExplanation.MatchString(candidate.text) {
			continue
		}
		if dependentOpening.MatchString(candidate.text) {
			score -= 1.3
		}
		if score < threshold {
			continue
		}
		if score > bestScore {
			best, bestScore = candidate, score
		}
	}
	return best
}

func answerOpenQuestion(ctx context.Context, question string) string {
	question = strings.Trim(strings.TrimSpace(factPreamble.ReplaceAllString(question, "")), " ?!.")
	lead := openQuestionLead.FindString(question)
	query := strings.TrimSpace(strings.TrimPrefix(question, lead))
	terms := openQuestionTerms(query)
	if len(terms) < 2 || len(terms) > 10 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3600*time.Millisecond)
	defer cancel()
	explain := strings.HasPrefix(strings.ToLower(lead), "why") || strings.HasPrefix(strings.ToLower(lead), "how") || strings.HasPrefix(strings.ToLower(lead), "what happens") || strings.HasPrefix(strings.ToLower(query), "keeps ")
	var required []string
	comparison := false
	if contrast := openComparison.FindStringSubmatch(query); contrast != nil {
		required = openQuestionTerms(contrast[1])
		before := strings.TrimSpace(strings.TrimSuffix(query, contrast[0]))
		if reference := openQuestionTerms(before); len(reference) > 1 {
			required = append([]string{reference[len(reference)-1]}, required...)
		}
		comparison = len(required) == 2
	} else if strings.HasPrefix(strings.ToLower(lead), "what happens") && len(terms) <= 5 {
		required = []string{terms[len(terms)-1]}
	}
	makeCandidates := func(root *html.Node, title, topic, citation string, bonus int) []openCandidate {
		var result []openCandidate
		for _, passage := range rankOpenPassages(root, topic, terms, required, explain) {
			if comparison && !openContrastGrounded(passage.text, required) {
				continue
			}
			passage.score += bonus
			result = append(result, openCandidate{passage, title, citation})
		}
		return result
	}
	const encyclopediaPages = 4
	results := make(chan []openCandidate, encyclopediaPages+1)
	keywords := openKeywords(query)
	go func() {
		hits := lookupOpenWiki(ctx, strings.Join(keywords, " "))
		focused := false
		for _, hit := range hits {
			focused = focused || openTermSet(hit.Title)[terms[0]]
		}
		if !focused && len(keywords) > 2 && ctx.Err() == nil {
			alternate := lookupOpenWiki(ctx, focusedOpenSearch(keywords))
			hits = append(alternate, hits...)
		}
		seen := make(map[string]bool)
		launched := 0
		for _, hit := range hits {
			if launched >= encyclopediaPages-1 || seen[hit.Path] || !openTitleAllowed(hit.Title, question) {
				continue
			}
			seen[hit.Path] = true
			i := launched
			launched++
			go func() {
				topic := strings.TrimSpace(hit.Title + " " + hit.Redirect)
				results <- makeCandidates(loadFactPage(ctx, hit), hit.Title, topic, "Wikipedia, "+hit.Title, 3*(encyclopediaPages-i))
			}()
		}
		for i := launched; i < encyclopediaPages-1; i++ {
			results <- nil
		}
	}()
	go func() {
		subjects := []string{stemQuestionWord(keywords[0])}
		if len(keywords) == 2 {
			subjects = append([]string{strings.Join(keywords, " ")}, subjects...)
		}
		for _, subject := range subjects {
			name := []rune(subject)
			name[0] = unicode.ToUpper(name[0])
			alias := string(name)
			hit := pageHit{Path: "/wiki/" + url.PathEscape(strings.ReplaceAll(alias, " ", "_")), Title: alias}
			root := loadFactPage(ctx, hit)
			if root == nil {
				continue
			}
			title := alias
			if heading := firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "firstHeading" }); heading != nil {
				title = nodeText(heading)
			}
			if !openTitleAllowed(title, question) {
				continue
			}
			if candidates := makeCandidates(root, title, title+" "+alias, "Wikipedia, "+title, 8); len(candidates) != 0 {
				results <- candidates
				return
			}
		}
		results <- nil
	}()
	go func() {
		sources := make(chan []editorialHit, 2)
		go func() { sources <- searchOpenIndex(ctx, strings.Join(keywords, " ")) }()
		go func() { sources <- editorialSearch(ctx, question, false) }()
		for i := 0; i < 2; i++ {
			select {
			case hits := <-sources:
				for _, hit := range hits {
					u, err := url.Parse(hit.address)
					if err != nil || !publicReferenceSite(u.Hostname()) || !openTermSet(hit.title)[terms[0]] {
						continue
					}
					if candidates := makeCandidates(readPublisherPage(ctx, hit), hit.title, hit.title, "Source, "+hit.address, 0); len(candidates) != 0 {
						results <- candidates
						return
					}
					break
				}
			case <-ctx.Done():
				i = 2
			}
		}
		results <- nil
	}()
	var candidates []openCandidate
	var grace *time.Timer
	var graceExpired <-chan time.Time
	defer func() {
		if grace != nil {
			grace.Stop()
		}
	}()
	for pending := encyclopediaPages + 1; pending > 0; pending-- {
		select {
		case <-ctx.Done():
			pending = 1
		case <-graceExpired:
			pending = 1
		case result := <-results:
			candidates = append(candidates, result...)
			if grace == nil {
				for _, candidate := range result {
					words := openTermSet(candidate.text)
					matched := 0
					for _, term := range terms {
						if words[term] {
							matched++
						}
					}
					if !candidate.intro && matched == len(terms) && !dependentOpening.MatchString(candidate.text) && (!explain || openMechanism.MatchString(candidate.text)) {
						// Give nearby sources a chance to finish without making
						// a self-contained answer wait for a slow search lane.
						grace = time.NewTimer(250 * time.Millisecond)
						graceExpired = grace.C
						break
					}
				}
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score == candidates[j].score {
			return candidates[i].title < candidates[j].title
		}
		return candidates[i].score > candidates[j].score
	})
	best := selectOpenCandidate(question, candidates, explain)
	if best.text == "" {
		return ""
	}
	return compactOpenAnswer(best.text, terms, explain) + " (" + best.citation + ")"
}

func compactOpenAnswer(passage string, terms []string, explain bool) string {
	parts := strings.Split(sentenceBreak.ReplaceAllString(passage, "$1\n$2"), "\n")
	for _, sentence := range parts {
		if len(parts) < 2 || len(sentence) > 230 || dependentOpening.MatchString(sentence) || explain && !openMechanism.MatchString(sentence) {
			continue
		}
		words := openTermSet(sentence)
		matched := 0
		for _, term := range terms {
			if words[term] {
				matched++
			}
		}
		if words[terms[0]] && matched == len(terms) {
			return sentence
		}
	}
	return passage
}

func openContrastGrounded(passage string, required []string) bool {
	for _, sentence := range strings.Split(sentenceBreak.ReplaceAllString(passage, "$1\n$2"), "\n") {
		boundary := openComparison.FindStringIndex(sentence)
		if boundary == nil {
			continue
		}
		before, after := openTermSet(sentence[:boundary[0]]), openTermSet(sentence[boundary[0]:])
		if before[required[0]] && after[required[1]] || before[required[1]] && after[required[0]] {
			return true
		}
	}
	return false
}

func publicReferenceSite(host string) bool {
	if host == "britannica.com" || strings.HasSuffix(host, ".britannica.com") {
		return true
	}
	for _, suffix := range []string{".gov", ".edu", ".ac.uk", ".gov.uk", ".gov.in"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
