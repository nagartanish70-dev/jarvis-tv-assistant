package main

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

// Search results need only article names. Fetching JSON avoids loading a rendered
// results page before the reader can start looking for a supported answer.
func searchEvidencePages(ctx context.Context, term string) ([]pageHit, error) {
	query := url.Values{"action": {"query"}, "list": {"search"}, "srnamespace": {"0"},
		"srlimit": {"3"}, "srprop": {"redirecttitle"}, "format": {"json"}, "srsearch": {term}}
	raw, err := webGet(ctx, "https://en.wikipedia.org/w/api.php?"+query.Encode(), 24<<10)
	var result struct {
		Query struct {
			Search []struct {
				Title    string `json:"title"`
				Redirect string `json:"redirecttitle"`
			} `json:"search"`
		} `json:"query"`
	}
	if err != nil || json.Unmarshal(raw, &result) != nil {
		return wikiSearch(ctx, term)
	}
	hits := make([]pageHit, 0, len(result.Query.Search))
	for _, page := range result.Query.Search {
		if page.Title == "" || strings.Contains(page.Title, ":") {
			continue
		}
		hit := pageHit{"/wiki/" + url.PathEscape(strings.ReplaceAll(page.Title, " ", "_")), page.Title, page.Redirect}
		if hit.matches(term) {
			return []pageHit{hit}, nil
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

type evidenceQuery struct {
	search  string
	subject string
	unit    string
	kind    string
}

var (
	countQuestion     = regexp.MustCompile(`(?i)^(?:how many|(?:the )?number of|count of) ([a-z][a-z-]*) (.+)$`)
	countFragment     = regexp.MustCompile(`(?i)^(.+?) ([a-z][a-z-]*) count$`)
	countField        = regexp.MustCompile(`(?i)^(?:what(?:'s| is) (?:the )?)?([a-z][a-z-]*) count (?:of|in|for) (.+)$`)
	countQualified    = regexp.MustCompile(`(?i)^how many ((?:adult|permanent|primary|deciduous|known|main|active|distinct|separate) [a-z][a-z-]*) (.+)$`)
	measureQuestion   = regexp.MustCompile(`(?i)^how (far|tall|high|deep|fast|heavy|long|wide) (?:(?:is|are|was|were|does|do|did) )?(.+)$`)
	measureFragment   = regexp.MustCompile(`(?i)^(?:what (?:is|are) (?:the )?)?(?:(distance|height|depth|speed|weight|length|width) (?:of|from|between|to) (.+)|(.+?) (distance|height|depth|speed|weight|length|width))$`)
	eventQuestion     = regexp.MustCompile(`(?i)^(?:when|what year|what date) (?:(?:did|was|were|is) )?(.+?) (sink|sank|happen|happened|occur|occurred|take place|took place|begin|began|start|started|end|ended|launch|launched|open|opened|discover|discovered|invent|invented|build|built|win|won|land|landed|fall|fell|collapse|collapsed)$`)
	discoveryQuestion = regexp.MustCompile(`(?i)^(?:who )?(discovered|identified) (.+)$`)
	listQuestion      = regexp.MustCompile(`(?i)^(?:what (?:are|were) (?:the )?(?:names of (?:the )?)?|(?:list|name) (?:the )?)([a-z][a-z-]+) (?:in|of|for|on) (.+)$`)
	compositionQuery  = regexp.MustCompile(`(?i)^(?:what (?:is|are) (.+?) (?:made (?:of|from)|composed of)|(?:composition|ingredients) of (.+))$`)
	purposeQuery      = regexp.MustCompile(`(?i)^(?:what (?:is|are) (.+?) used for|what (?:does|do) (.+?) do|(?:purpose|function|role) of (.+))$`)
	pointQuestion     = regexp.MustCompile(`(?i)^(?:at )?what (?:temperature|temp) (?:does|will|did) (.+?) (boil|melt|freeze)$`)
	pointField        = regexp.MustCompile(`(?i)^(?:what is (?:the )?)?(?:(boiling|melting|freezing) point (?:of|for) (.+)|(.+?) (boiling|melting|freezing) point)$`)
)

var measurementUnits = map[string]string{
	"far":   `(?:km|kilomet(?:er|re)s?|mi|miles?|light[- ]years?|astronomical units?)`,
	"tall":  `(?:m|km|met(?:er|re)s?|ft|feet|centimet(?:er|re)s?|cm|inches)`,
	"deep":  `(?:m|km|met(?:er|re)s?|kilomet(?:er|re)s?|ft|feet|mi|miles?)`,
	"fast":  `(?:m/s|km/s|km/h|mph|kilomet(?:er|re)s? per (?:hour|second)|met(?:er|re)s? per second|miles? per (?:hour|second))`,
	"heavy": `(?:kg|kilograms?|g|grams?|tonnes?|tons?|pounds?|lbs?)`,
	"long":  `(?:years?|months?|weeks?|days?|hours?|minutes?|seconds?|m|km|met(?:er|re)s?|kilomet(?:er|re)s?|mi|miles?)`,
	"wide":  `(?:m|km|met(?:er|re)s?|kilomet(?:er|re)s?|ft|feet|mi|miles?)`,
}

var extraSearchWords = map[string]bool{
	"there": true, "have": true, "has": true, "had": true, "from": true, "between": true,
	"much": true, "exactly": true, "away": true, "last": true, "take": true,
}

func evidenceTerms(text string) []string {
	var terms []string
	for _, word := range factWords(text) {
		if !linkageWords[word] && !extraSearchWords[word] {
			terms = append(terms, word)
		}
	}
	return terms
}

func parseEvidence(input string) (evidenceQuery, bool) {
	input = strings.TrimSpace(strings.TrimRight(input, " ?!."))
	input = spokenFiller.ReplaceAllString(factPreamble.ReplaceAllString(input, ""), " ")
	unit, subject := "", ""
	if m := countQuestion.FindStringSubmatch(input); m != nil {
		unit, subject = m[1], m[2]
		if qualified := countQualified.FindStringSubmatch(input); qualified != nil {
			unit, subject = qualified[1], qualified[2]
		}
	} else if m := countField.FindStringSubmatch(input); m != nil {
		unit, subject = m[1], m[2]
	} else if m := countFragment.FindStringSubmatch(input); m != nil {
		subject, unit = m[1], m[2]
	}
	if unit != "" {
		subject = humanCountSubject(subject)
		return evidenceQuery{search: unit + " " + strings.Join(evidenceTerms(subject), " "), subject: subject, unit: unit, kind: "count"}, true
	}
	for _, relation := range []struct {
		pattern *regexp.Regexp
		kind    string
	}{{compositionQuery, "composition"}, {purposeQuery, "purpose"}} {
		if m := relation.pattern.FindStringSubmatch(input); m != nil {
			for _, entry := range m[1:] {
				if entry != "" {
					return evidenceQuery{search: strings.Join(evidenceTerms(entry), " ") + " " + relation.kind, subject: entry, kind: relation.kind}, true
				}
			}
		}
	}
	phase, substance := "", ""
	if m := pointQuestion.FindStringSubmatch(input); m != nil {
		phase, substance = map[string]string{"boil": "boiling", "melt": "melting", "freeze": "freezing"}[strings.ToLower(m[2])], m[1]
	} else if m := pointField.FindStringSubmatch(input); m != nil {
		phase, substance = strings.ToLower(m[1]), m[2]
		if phase == "" {
			phase, substance = strings.ToLower(m[4]), m[3]
		}
	}
	if phase != "" {
		return evidenceQuery{search: strings.Join(evidenceTerms(substance), " ") + " " + phase + " point", subject: substance, unit: phase, kind: "phase"}, true
	}
	if m := listQuestion.FindStringSubmatch(input); m != nil {
		return evidenceQuery{search: m[1] + " " + strings.Join(evidenceTerms(m[2]), " "), subject: m[2], unit: m[1], kind: "list"}, true
	}
	if m := discoveryQuestion.FindStringSubmatch(input); m != nil {
		return evidenceQuery{search: strings.TrimPrefix(strings.ToLower(m[2]), "the "), subject: m[2], kind: "discovery"}, true
	}
	if m := eventQuestion.FindStringSubmatch(input); m != nil {
		return evidenceQuery{search: m[1] + " " + m[2], subject: m[1], unit: m[2], kind: "date"}, true
	}
	measure := ""
	if m := measureQuestion.FindStringSubmatch(input); m != nil {
		// A request to explain how a named process works belongs to the definition path.
		if strings.HasSuffix(strings.ToLower(m[2]), " work") {
			return evidenceQuery{}, false
		}
		measure, subject = strings.ToLower(m[1]), m[2]
		if measure == "high" {
			measure = "tall"
		}
	} else if m := measureFragment.FindStringSubmatch(input); m != nil {
		name := m[1]
		subject = m[2]
		if name == "" {
			subject, name = m[3], m[4]
		}
		measure = map[string]string{"distance": "far", "height": "tall", "depth": "deep", "speed": "fast", "weight": "heavy", "length": "long", "width": "wide"}[strings.ToLower(name)]
	}
	if measure == "" {
		return evidenceQuery{}, false
	}
	keyword := map[string]string{"far": "distance", "tall": "height", "deep": "depth", "fast": "speed", "heavy": "weight", "long": "length", "wide": "width"}[measure]
	return evidenceQuery{search: strings.Join(evidenceTerms(subject), " ") + " " + keyword, subject: subject, unit: measure, kind: "measure"}, true
}

const numericWords = `(?:\d+(?:[.,]\d+)*(?:\s+(?:million|billion|trillion))?|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety)(?:[- ](?:one|two|three|four|five|six|seven|eight|nine))?`

const calendarMonth = `(?:January|February|March|April|May|June|July|August|September|October|November|December)`
const fullCalendarDate = `(?:\d{1,2} ` + calendarMonth + ` \d{4}|` + calendarMonth + ` \d{1,2},? \d{4})`

var calendarDate = regexp.MustCompile(`(?i)\b` + fullCalendarDate + `\b`)
var preciseYear = regexp.MustCompile(`^(?:1[0-9]{3}|20[0-9]{2})$`)
var dateSpan = regexp.MustCompile(`(?i)\b(` + fullCalendarDate + `|\d{4})\s*(?:[-–—]|to)\s*(` + fullCalendarDate + `|\d{4})\b`)

func eventAction(verb string) (statement, verbs string) {
	switch strings.ToLower(verb) {
	case "start", "started", "begin", "began":
		return "began", "began|started|commenced"
	case "end", "ended":
		return "ended", "ended|concluded|finished"
	case "happen", "happened", "occur", "occurred", "take place", "took place":
		return "took place", "occurred|happened|took place|was held"
	case "sink", "sank":
		return "sank", "sank|was sunk"
	case "fall", "fell", "collapse", "collapsed":
		return "fell", "fell|collapsed|was opened"
	case "land", "landed":
		return "landed", "landed|touched down"
	case "launch", "launched":
		return "launched", "(?:was )?launched|lifted off"
	case "open", "opened":
		return "opened", "(?:was )?opened"
	case "discover", "discovered":
		return "was discovered", "was discovered"
	case "invent", "invented":
		return "was invented", "was invented|was created"
	case "build", "built":
		return "was built", "was built|was completed|was constructed"
	case "win", "won":
		return "won", "won|was won"
	}
	return "", ""
}

func spokenDate(subject, action, date string) string {
	date = strings.TrimSpace(date)
	if preciseYear.MatchString(date) {
		return subject + " " + action + " in " + date + "."
	}
	for _, layout := range []string{"2 January 2006", "January 2, 2006", "January 2 2006"} {
		if parsed, err := time.Parse(layout, date); err == nil {
			return subject + " " + action + " on " + parsed.Format("January 2, 2006") + "."
		}
	}
	return ""
}

func chronology(root *html.Node, title string, q evidenceQuery, exact bool) string {
	if root == nil || firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "disambigbox" }) != nil {
		return ""
	}
	action, verbs := eventAction(q.unit)
	if verbs == "" {
		return ""
	}
	if exact {
		box := firstNode(root, func(n *html.Node) bool { return hasClass(n, "infobox") })
		if box != nil {
			if answer := infoboxMilestone(box, title, action); answer != "" {
				return answer
			}
			// An article-wide range supports the start/end of that event. It
			// doesn't establish a particular milestone during the event.
			if action == "began" || action == "ended" || action == "took place" {
				dateRow := firstNode(box, func(n *html.Node) bool {
					if !isTag(n, "tr") {
						return false
					}
					for cell := n.FirstChild; cell != nil; cell = cell.NextSibling {
						if isTag(cell, "th") && equalTitle(nodeText(cell), "Date") {
							return true
						}
					}
					return false
				})
				if cell := fieldData(dateRow); cell != nil {
					raw := nodeText(cell)
					if dates := dateSpan.FindStringSubmatch(raw); dates != nil && action != "took place" {
						index := 1
						if action == "ended" {
							index = 2
						}
						return spokenDate(title, action, dates[index])
					}
					if dates := calendarDate.FindAllString(raw, 2); len(dates) == 1 && action == "took place" {
						return spokenDate(title, action, dates[0])
					}
				}
			}
		}
	}
	name := strings.TrimPrefix(strings.TrimSpace(strings.ToLower(q.subject)), "the ")
	if name == "" {
		return ""
	}
	entity := regexp.QuoteMeta(name)
	if exact {
		entity += "|" + regexp.QuoteMeta(strings.TrimPrefix(strings.ToLower(title), "the "))
	}
	subject := `(?:the )?(?:` + entity + `)`
	statement := subject + `\s+(?:(?:officially|first|finally|formally) )?(?:` + verbs + `)`
	trailing := regexp.MustCompile(`(?i)^` + statement + `\s+(?:(?:in the (?:early|late) hours of|on|in|during)\s+)?(` + fullCalendarDate + `|\d{4})\b`)
	leading := regexp.MustCompile(`(?i)^(?:on|in)\s+(` + fullCalendarDate + `|\d{4})\s*,?\s+` + statement + `\b`)
	var answer string
	paragraphs := 0
	walk(root, func(n *html.Node) bool {
		if answer != "" || paragraphs >= 24 || isTag(n, "table") || isTag(n, "nav") || isTag(n, "aside") {
			return false
		}
		if !isTag(n, "p") {
			return true
		}
		paragraphs++
		for _, sentence := range strings.Split(sentenceBreak.ReplaceAllString(nodeText(n), "$1\n$2"), "\n") {
			for _, pattern := range []*regexp.Regexp{trailing, leading} {
				if match := pattern.FindStringSubmatch(strings.TrimSpace(sentence)); match != nil {
					label := title
					if !exact {
						label = strings.TrimSpace(q.subject)
					}
					answer = spokenDate(label, action, match[1])
					if answer != "" {
						return false
					}
				}
			}
		}
		return false
	})
	return answer
}

func infoboxMilestone(box *html.Node, title string, action string) string {
	label := map[string]string{"landed": "Landing date", "launched": "Launch date", "opened": "Opening date"}[action]
	if label == "" {
		return ""
	}
	var section string
	var dated []string
	var moonDate string
	walk(box, func(n *html.Node) bool {
		if !isTag(n, "tr") {
			return true
		}
		for cell := n.FirstChild; cell != nil; cell = cell.NextSibling {
			if !isTag(cell, "th") {
				continue
			}
			if equalTitle(nodeText(cell), label) {
				cell := fieldData(n)
				if cell == nil {
					continue
				}
				date := calendarDate.FindString(nodeText(cell))
				if date != "" {
					dated = append(dated, date)
					if action == "landed" && (strings.Contains(section, "lunar lander") || strings.Contains(section, "lunar landing")) {
						moonDate = date
					}
				}
			} else if attr(cell, "colspan") != "" {
				section = strings.ToLower(nodeText(cell))
			}
		}
		return true
	})
	if moonDate != "" {
		return spokenDate(title, "landed on the Moon", moonDate)
	}
	if len(dated) == 1 {
		return spokenDate(title, action, dated[0])
	}
	return ""
}

func answerChronology(ctx context.Context, q evidenceQuery) string {
	name := strings.TrimSpace(q.subject)
	if strings.HasPrefix(strings.ToLower(name), "the ") {
		name = strings.TrimSpace(name[4:])
	}
	if name == "" || strings.ContainsAny(name, ":/?#") {
		return ""
	}
	candidates := make(chan string, 2)
	read := func(hit pageHit, exact bool, eventTitle string) string {
		body, err := webOpen(ctx, "https://en.wikipedia.org"+hit.Path)
		if err != nil {
			return ""
		}
		defer body.Close()
		root, err := html.Parse(io.LimitReader(body, 320<<10))
		if err != nil {
			return ""
		}
		if heading := firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "firstHeading" }); heading != nil {
			hit.Title = nodeText(heading)
		}
		if eventTitle != "" && sameTopic(hit.Title, eventTitle) {
			articleEvent := q
			articleEvent.unit = "occurred"
			articleEvent.subject = hit.Title
			if reply := chronology(root, hit.Title, articleEvent, true); reply != "" {
				return reply + " (Wikipedia, " + hit.Title + ")"
			}
		}
		if reply := chronology(root, hit.Title, q, exact); reply != "" {
			return reply + " (Wikipedia, " + hit.Title + ")"
		}
		return ""
	}
	go func() {
		letters := []rune(name)
		letters[0] = unicode.ToUpper(letters[0])
		title := string(letters)
		candidates <- read(pageHit{Path: "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_")), Title: title}, true, "")
	}()
	go func() {
		action, _ := eventAction(q.unit)
		if noun := map[string]string{"fell": "Fall", "sank": "Sinking", "opened": "Opening"}[action]; noun != "" {
			title := noun + " of the " + name
			if reply := read(pageHit{Path: "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_")), Title: title}, false, title); reply != "" {
				candidates <- reply
				return
			}
		}
		hits := lookupOpenWiki(ctx, name)
		for _, hit := range hits[:min(2, len(hits))] {
			if reply := read(hit, hit.matches(name) || equivalentTopic(hit.Title, name), ""); reply != "" {
				candidates <- reply
				return
			}
		}
		candidates <- ""
	}()
	var partial string
	for i := 0; i < 2; i++ {
		select {
		case reply := <-candidates:
			if calendarDate.MatchString(reply) {
				return reply
			}
			if reply != "" {
				partial = reply
			}
		case <-ctx.Done():
			return partial
		}
	}
	return partial
}

var personName = `[\p{Lu}][\p{Ll}'’.-]+(?:\s+[\p{Lu}][\p{Ll}'’.-]+){1,3}`
var discoveryValue = regexp.MustCompile(`\b(?:(?:[Dd]iscovered|[Ii]dentified)(?:\s+in\s+\d{4})?\s+by\s+(?:[\p{Lu}][\p{Ll}]+ [\p{Ll}]+ )?(` + personName +
	`)|(` + personName + `)\s+(?:first\s+)?(?:discovered|identified)\b|(?:discovery|identification)\s+of[^.!?]{0,45}\bby\s+(` + personName + `))`)
var sentenceBreak = regexp.MustCompile(`([.!?])\s+(?:["“])?([\p{Lu}])`)
var compositionValue = regexp.MustCompile(`(?i)\b(?:made (?:up )?of|composed of|consist(?:s|ing) of|comprises|mixture of|contains? (?:mostly|primarily))\b`)
var purposeValue = regexp.MustCompile(`(?i)\b(?:used (?:to|for)|functions? as|purpose is to|helps? (?:to|with)|role is to)\b`)
var humanExpressions = regexp.MustCompile(`(?i)\b(?:a person(?:'s body)?|humankind|human beings?)\b`)

func humanCountSubject(subject string) string {
	return humanExpressions.ReplaceAllString(subject, "human")
}

var measurementContext = map[string][]string{
	"far":   {"distance", "orbit", "away", " apart"},
	"tall":  {"elevation", "height", "above sea level", "high", "tall"},
	"deep":  {"depth", "deep", "below sea level"},
	"fast":  {"speed", "velocity", " fast"},
	"heavy": {"weight", "weigh", "mass", "heavy"},
	"long":  {"length", "long", "last"},
	"wide":  {"width", "wide", "diameter", "across"},
}

func evidenceUnit(unit string) string {
	if modifier, noun, ok := strings.Cut(unit, " "); ok {
		return regexp.QuoteMeta(modifier) + "[ -]+" + evidenceUnit(noun)
	}
	switch strings.ToLower(unit) {
	case "teeth", "tooth":
		return `(?:teeth|tooth)`
	case "people", "person":
		return `(?:people|persons?)`
	case "children", "child":
		return `(?:children|child)`
	default:
		unit = strings.ToLower(unit)
		if strings.HasSuffix(unit, "ies") {
			return regexp.QuoteMeta(strings.TrimSuffix(unit, "ies")) + "(?:y|ies)"
		}
		return regexp.QuoteMeta(strings.TrimSuffix(unit, "s")) + "s?"
	}
}

func evidenceValue(q evidenceQuery) *regexp.Regexp {
	switch q.kind {
	case "count":
		unit := evidenceUnit(q.unit)
		adjective := map[string]string{"sides": "sided", "legs": "legged"}[strings.ToLower(q.unit)]
		quantity := numericWords + `[\s-]+`
		if !strings.Contains(q.unit, " ") {
			quantity += `(?:adult |permanent |primary |deciduous |known |separate |distinct |main |active )?`
		}
		quantity += unit
		if adjective != "" {
			quantity += "|" + numericWords + "-" + adjective
		}
		return regexp.MustCompile(`(?i)\b(?:` + quantity + `)\b`)
	case "measure":
		return regexp.MustCompile(`(?i)\b` + numericWords + `\s*` + measurementUnits[q.unit] + `\b`)
	case "discovery":
		return discoveryValue
	case "composition":
		return compositionValue
	case "purpose":
		return purposeValue
	case "phase":
		return regexp.MustCompile(`(?i)\b-?` + numericWords + `\s*(?:°\s*[CF]|degrees?\s+(?:Celsius|Fahrenheit)|kelvins?)\b`)
	default:
		return nil
	}
}

func evidenceTermSet(text string) map[string]bool {
	words := map[string]bool{}
	for _, word := range factWords(text) {
		words[word] = true
		if len(word) > 4 && strings.HasSuffix(word, "s") {
			words[strings.TrimSuffix(word, "s")] = true
		}
	}
	return words
}

type evidenceMatch struct {
	text  string
	score int
}

func selectEvidence(root *html.Node, title string, q evidenceQuery) evidenceMatch {
	if q.kind == "date" {
		if answer := chronology(root, title, q, equivalentTopic(title, q.subject)); answer != "" {
			return evidenceMatch{answer, 25}
		}
		return evidenceMatch{}
	}
	pattern := evidenceValue(q)
	terms := evidenceTerms(q.subject)
	titleTerms := evidenceTermSet(title)
	best := evidenceMatch{}
	paragraph := 0
	limit := 28
	if (q.kind == "discovery" || q.kind == "composition") && equivalentTopic(title, q.subject) {
		limit = 100
	}
	walk(root, func(n *html.Node) bool {
		if paragraph >= limit || isTag(n, "table") || isTag(n, "nav") || isTag(n, "aside") {
			return false
		}
		if !isTag(n, "p") && !(q.kind == "composition" && isTag(n, "figcaption")) {
			return true
		}
		paragraph++
		raw := nodeText(n)
		parts := strings.Split(sentenceBreak.ReplaceAllString(raw, "$1\n$2"), "\n")
		for _, candidate := range parts {
			clean := aside.ReplaceAllString(candidate, "")
			if len([]rune(candidate)) > 315 || strings.HasSuffix(strings.TrimSpace(candidate), ":") {
				continue
			}
			lower := strings.ToLower(candidate)
			// Counts and measurements need a number attached to the requested unit.
			var value []int
			if pattern != nil {
				value = pattern.FindStringIndex(clean)
				if value == nil {
					continue
				}
			}
			if q.kind == "phase" {
				rootVerb := map[string]string{"boiling": "boil", "freezing": "freez", "melting": "melt"}[q.unit]
				if !strings.Contains(lower, rootVerb) {
					continue
				}
			}
			if q.kind == "composition" || q.kind == "purpose" {
				head := evidenceTermSet(clean[:value[0]])
				matched := 0
				for _, term := range terms {
					if head[term] || head[stemQuestionWord(term)] {
						matched++
					}
				}
				isPronoun := strings.HasPrefix(strings.ToLower(clean), "it ") || strings.HasPrefix(strings.ToLower(clean), "they ")
				if matched < len(terms) && !(paragraph <= 3 && isPronoun && equivalentTopic(title, q.subject)) {
					continue
				}
			}
			if q.kind == "list" && (!strings.Contains(lower, " and ") || strings.Count(candidate, ",") < 2 ||
				!strings.Contains(lower, strings.TrimSuffix(strings.ToLower(q.unit), "s"))) {
				continue
			}
			words := evidenceTermSet(candidate)
			score := max(0, 10-paragraph)
			covered := 0
			for _, term := range terms {
				term = strings.TrimSuffix(term, "s")
				if words[term] || titleTerms[term] {
					covered++
					score += 8
					if words[term] {
						score += 2
					}
				}
			}
			// Don't use a promising number from an unrelated passage.
			if covered == 0 || (covered < len(terms) && (len(terms) < 2 || covered < len(terms)-1)) {
				continue
			}
			if covered < len(terms) {
				score -= 8
			}
			if q.kind == "count" {
				if !openTitleAllowed(title, q.subject) {
					continue
				}
				before := strings.ToLower(strings.TrimSpace(clean[:value[0]]))
				if strings.HasSuffix(before, " first") || strings.HasSuffix(before, " last") || strings.HasSuffix(before, " remaining") ||
					strings.HasSuffix(before, "length of") {
					continue
				}
				if strings.Contains(lower, "total") || strings.Contains(lower, "consists of") ||
					strings.Contains(lower, "consisting of") || strings.Contains(lower, "contain") {
					score += 9
				}
				if strings.Contains(lower, "adult") && !strings.Contains(strings.ToLower(q.subject), "child") {
					score += 3
				}
				for _, restriction := range []string{" alone ", " each ", " per ", "remaining ", " only ", " in both "} {
					if strings.Contains(lower, restriction) {
						score -= 9
						break
					}
				}
				// Don't substitute a different life stage for the one the user asked about.
				for _, age := range []string{"adult", "newborn", "infant", "child"} {
					if strings.Contains(strings.ToLower(q.subject), age) && !strings.Contains(lower, age) {
						score = 0
					}
				}
			}
			if q.kind == "discovery" {
				for _, name := range discoveryValue.FindStringSubmatch(clean)[1:] {
					if name != "" {
						for _, prefix := range []string{"When ", "After ", "Although ", "While "} {
							name = strings.TrimPrefix(name, prefix)
						}
						candidate = name + " is credited with discovering " + strings.TrimSpace(q.subject) + "."
						break
					}
				}
			}
			if q.kind == "count" && strings.Contains(lower, "(from greek") {
				candidate = clean
			}
			if q.kind == "measure" {
				for _, clue := range measurementContext[q.unit] {
					if strings.Contains(lower, clue) {
						score += 6
						break
					}
				}
			}
			if q.kind == "composition" && (strings.Contains(lower, " atom") || strings.Contains(lower, " molecule") || strings.Contains(lower, "%")) {
				score += 9
			}
			if score > best.score {
				best = evidenceMatch{strings.TrimRight(strings.TrimSpace(candidate), ". ") + ".", score}
			}
		}
		return false
	})
	return best
}

func answerFromEvidence(ctx context.Context, q evidenceQuery) string {
	if q.kind == "date" {
		return answerChronology(ctx, q)
	}
	subject := strings.Join(evidenceTerms(q.subject), " ")
	searches := []string{q.search}
	if subject != "" && !equalTitle(q.search, subject) {
		searches = append(searches, subject)
	}
	if q.kind == "measure" {
		// Both word orders occur in article titles, such as "Speed of light".
		if last := strings.LastIndexByte(q.search, ' '); last > 0 {
			searches = append(searches, q.search[last+1:]+" of "+subject)
		}
	}
	type searchResult struct {
		index int
		hits  []pageHit
	}
	discovered := make(chan searchResult, len(searches))
	for i, term := range searches {
		go func() {
			hits, _ := searchEvidencePages(ctx, term)
			discovered <- searchResult{i, hits}
		}()
	}
	ranked := make([][]pageHit, len(searches))
	for range searches {
		result := <-discovered
		ranked[result.index] = result.hits
	}
	hits := []pageHit{}
	seen := map[string]bool{}
	for rank := 0; rank < 3 && len(hits) < 5; rank++ {
		for _, group := range ranked {
			if rank >= len(group) || len(hits) >= 5 {
				continue
			}
			hit := group[rank]
			if seen[hit.Path] || strings.HasSuffix(hit.Title, " (disambiguation)") {
				continue
			}
			seen[hit.Path] = true
			hits = append(hits, hit)
		}
	}
	type result struct {
		match evidenceMatch
		hit   pageHit
		rank  int
	}
	results := make(chan result, len(hits))
	metric := ""
	if q.kind == "measure" {
		parts := strings.Fields(q.search)
		metric = parts[len(parts)-1]
	}
	for i, hit := range hits {
		go func() {
			var match evidenceMatch
			root := loadFactPage(ctx, hit)
			if root != nil {
				match = selectEvidence(root, hit.Title, q)
				if match.text != "" && (hit.matches(subject) || sameTopic(hit.Title, subject) || sameTopic(hit.Redirect, subject)) {
					match.score += 30
				}
				if match.text != "" && metric != "" && strings.HasPrefix(strings.ToLower(hit.Title), metric+" of ") {
					match.score += 12
				}
			}
			results <- result{match, hit, i}
		}()
	}
	best := result{}
	for range hits {
		select {
		case candidate := <-results:
			if candidate.match.score > best.match.score || (candidate.match.score > 0 && candidate.match.score == best.match.score && candidate.rank < best.rank) {
				best = candidate
			}
		case <-ctx.Done():
			if best.match.text == "" {
				return ""
			}
			return best.match.text + " (Wikipedia, " + best.hit.Title + ")"
		}
	}
	if best.match.text == "" {
		return ""
	}
	return best.match.text + " (Wikipedia, " + best.hit.Title + ")"
}
