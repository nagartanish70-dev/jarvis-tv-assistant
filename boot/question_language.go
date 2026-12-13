package main

import (
	"bytes"
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

// Rewrite recurring speech forms without storing answers or names of individual subjects.
var factRewrites = []struct {
	pattern *regexp.Regexp
	value   string
}{
	{regexp.MustCompile(`(?i)^(?:what(?:'s| is| was) (?:the )?(?:(?:total|exact) )?(?:number|count) of|how many)\b`), "how many"},
	{regexp.MustCompile(`(?i)^(how many .+?) (?:are there|are found|are present) (in|on) (.+)$`), "${1} ${2} ${3}"},
	{regexp.MustCompile(`(?i)^(.+?)[, ]+(?:has|have|contains?|is (?:made up of|composed of)|consists? of) how many (.+)$`), "how many ${2} in ${1}"},
	{regexp.MustCompile(`(?i)^(.+?)[, ]+how many ([a-z][a-z-]*)(?: (?:are there|does it have|do they have))?$`), "how many ${2} in ${1}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:were|was|is) (?:first )?(discovered|identified|invented|written|directed) by (?:who|whom)$`), "who ${2} ${1}"},
	{regexp.MustCompile(`(?i)^who (?:was|is) (?:the )?(?:person|guy|woman|man|scientist|researcher|writer) (?:who|that) (.+)$`), "who ${1}"},
	{regexp.MustCompile(`(?i)^what(?:'s| is| was) (?:the )?name of (?:the )?(?:(?:person|guy|woman|man|scientist|researcher|writer) (?:who|that)) (.+)$`), "who ${1}"},
	{regexp.MustCompile(`(?i)^who (?:first )?found (.+)$`), "who discovered ${1}"},
	{regexp.MustCompile(`(?i)^who written (.+)$`), "who wrote ${1}"},
	{regexp.MustCompile(`(?i)^(?:what (?:does|do) (.+?) mean|meaning (.+))$`), "define ${1}${2}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:who wrote it|who wrote|by which author)$`), "who wrote ${1}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:who discovered it|who discovered|who found it)$`), "who discovered ${1}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:what year|what date|when exactly|when was it)$`), "when did ${1}"},
	{regexp.MustCompile(`(?i)^what(?:'s| is| was) the date (.+)$`), "when did ${1}"},
	{regexp.MustCompile(`(?i)^(when|what year|what date) (.+?) went down$`), "${1} ${2} sink"},
	{regexp.MustCompile(`(?i)^(when|what year|what date) did (.+?) go down$`), "${1} did ${2} sink"},
	{regexp.MustCompile(`(?i)^where (?:exactly )?(?:is|was) (.+?) (?:located|situated|found)$`), "where is ${1}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:located where|where located)$`), "where is ${1}"},
	{regexp.MustCompile(`(?i)^what (?:causes|makes|leads to|is the reason for) (.+)$`), "why ${1}"},
	{regexp.MustCompile(`(?i)^([^,]+?)[, ]+why(?: (.+))?$`), "why ${1} ${2}"},
	{regexp.MustCompile(`(?i)^how (?:is|are|does|do) (.+?) (?:form|forms|formed|occur|occurs|happen|happens)$`), "why ${1}"},
	{regexp.MustCompile(`(?i)^(.+?) (?:spelled|defined) how$`), "define ${1}"},
}

var factContractions = strings.NewReplacer("’", "'", "whats ", "what's ", "whos ", "who's ", "wheres ", "where's ")
var openingContraction = regexp.MustCompile(`(?i)^(who|what|where|when|how)'s\s+`)
var frontCount = regexp.MustCompile(`(?i)^(?:in|on) (.+?),? how many ([a-z].+|[a-z])$`)
var countSubject = regexp.MustCompile(`(?i)^how many\b`)
var ageWords = regexp.MustCompile(`(?i)\b(?:grown[ -]ups?|newborn babies|newborn baby|human beings?|people's bodies)\b`)
var plainLanguage = regexp.MustCompile(`(?i)[, ]+(?:(?:in )?simple (?:words|terms)|in plain english|briefly|in a sentence)$`)

var comparisonQuestion = regexp.MustCompile(`(?i)^(?:(?:what(?:'s| is) (?:the )?)?(?:difference|differences) between (.+?) and (.+)|how (?:is|does) (.+?) (?:differ|different) from (.+)|(.+?) (?:versus|vs\.?) (.+))$`)

func normalizeFactQuestion(text string) string {
	text = strings.TrimSpace(strings.TrimRight(text, " ?!."))
	text = strings.Join(strings.Fields(text), " ")
	text = factContractions.Replace(text)
	text = strings.TrimSpace(spokenFiller.ReplaceAllString(factPreamble.ReplaceAllString(text, ""), " "))
	text = openingContraction.ReplaceAllString(text, "${1} is ")
	text = plainLanguage.ReplaceAllString(text, "")
	if m := frontCount.FindStringSubmatch(text); m != nil {
		text = "how many " + m[2] + " in " + strings.Trim(m[1], ", ")
	}
	for _, rule := range factRewrites {
		text = rule.pattern.ReplaceAllString(text, rule.value)
	}
	text = strings.TrimSpace(text)
	if countSubject.MatchString(text) {
		text = ageWords.ReplaceAllStringFunc(text, func(value string) string {
			switch strings.ToLower(value) {
			case "grown up", "grown-up", "grown ups", "grown-ups":
				return "adult"
			case "newborn baby", "newborn babies":
				return "newborn"
			default:
				return "humans"
			}
		})
	}
	return text
}

func compareTopics(text string) (string, string, bool) {
	m := comparisonQuestion.FindStringSubmatch(text)
	if m == nil {
		return "", "", false
	}
	for i := 1; i < len(m); i += 2 {
		if left, right := strings.TrimSpace(m[i]), strings.TrimSpace(m[i+1]); left != "" && right != "" {
			return left, right, !sameTopic(left, right)
		}
	}
	return "", "", false
}

type topicDefinition struct {
	value string
	title string
}

func simpleDefinition(ctx context.Context, topic string) string {
	topic = strings.TrimPrefix(topic, "the ")
	title := []rune(topic)
	if len(title) == 0 || strings.ContainsAny(topic, ":/#") {
		return ""
	}
	title[0] = unicode.ToUpper(title[0])
	canonical := string(title)
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	address := "https://simple.wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(canonical, " ", "_"))
	raw, err := webGet(ctx, address, 210<<10)
	if err != nil {
		return ""
	}
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	if value := readFact(root, factQuery{Kind: "summary"}, canonical); value != "" {
		return value + " (Simple English Wikipedia, " + canonical + ")"
	}
	return ""
}

func lookupDefinition(ctx context.Context, topic string) topicDefinition {
	hits, err := wikiSearch(ctx, topic)
	if err != nil {
		return topicDefinition{}
	}
	for _, hit := range hits {
		if !hit.matches(topic) && !equivalentTopic(hit.Title, topic) && !equivalentTopic(hit.Redirect, topic) {
			continue
		}
		if root := loadFactPage(ctx, hit); root != nil {
			if definition := readFact(root, factQuery{Topic: topic, Kind: "summary"}, hit.Title); definition != "" {
				return topicDefinition{definition, hit.Title}
			}
		}
	}
	return topicDefinition{}
}

func compareDefinitions(ctx context.Context, left, right string) string {
	first := make(chan topicDefinition, 1)
	go func() { first <- lookupDefinition(ctx, left) }()
	second := lookupDefinition(ctx, right)
	one := <-first
	if one.value == "" || second.value == "" {
		return "I couldn't verify both topics. Try giving their full names."
	}
	return one.value + " " + second.value + " (Wikipedia, " + one.title + " and " + second.title + ")"
}

func equivalentTopic(a, b string) bool {
	a = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(a)), "the ")
	b = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(b)), "the ")
	left, right := factWords(a), factWords(b)
	if len(left) != len(right) || len(left) == 0 {
		return false
	}
	for i, word := range left {
		if stemQuestionWord(word) != stemQuestionWord(right[i]) {
			return false
		}
	}
	return true
}

func stemQuestionWord(word string) string {
	if irregular := map[string]string{"leaves": "leaf", "people": "person", "children": "child", "teeth": "tooth", "feet": "foot"}[word]; irregular != "" {
		return irregular
	}
	if len(word) > 4 {
		if strings.HasSuffix(word, "ies") {
			return strings.TrimSuffix(word, "ies") + "y"
		}
		if strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us") && !strings.HasSuffix(word, "is") {
			return strings.TrimSuffix(word, "s")
		}
	}
	return word
}
