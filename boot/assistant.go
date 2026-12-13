package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var webClient = &http.Client{Timeout: 7 * time.Second, Transport: &http.Transport{
	ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second,
	DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: 4 * time.Second}
		if os.Getenv("TV_APP") == "1" {
			var ipv4 net.IP
			for i := 0; i < 7; i++ {
				b, _ := os.ReadFile(host + ".ip")
				ipv4 = net.ParseIP(strings.TrimSpace(string(b))).To4()
				if ipv4 != nil {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(250 * time.Millisecond):
				}
			}
			if ipv4 == nil {
				return nil, fmt.Errorf("address lookup unavailable")
			}
			address = net.JoinHostPort(ipv4.String(), port)
		}
		return dialer.DialContext(ctx, network, address)
	}}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) < 3 && req.URL.Scheme == "https" && req.URL.Host == via[0].URL.Host &&
		(req.URL.Host == "en.wikipedia.org" || req.URL.Host == "simple.wikipedia.org") && strings.HasPrefix(req.URL.Path, "/wiki/") {
		return nil
	}
	return http.ErrUseLastResponse
}}

func webGet(ctx context.Context, address string, limit int64) ([]byte, error) {
	body, err := webOpen(ctx, address)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, limit))
}

func webOpen(ctx context.Context, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mi TV Voice/1.0 (personal TV remote)")
	req.Header.Set("Accept-Language", "en-IN,en;q=0.8")
	res, err := webClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}

var youtubeID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
var resultID = regexp.MustCompile(`"videoRenderer"\s*:\s*\{\s*"videoId"\s*:\s*"([A-Za-z0-9_-]{11})"`)
var youtubeSuffix = regexp.MustCompile(`(?i)\s+on\s+you\s*tube(?:rs?)?[.!?]*$`)
var youtubePrefix = regexp.MustCompile(`(?i)^play\s+(?:on\s+)?you\s*tube(?:rs?)?\s+`)
var webCache sync.Map

func youtubeURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "://") {
		if !strings.HasPrefix(lower, "youtu.be/") && !strings.HasPrefix(lower, "youtube.com/") && !strings.HasPrefix(lower, "www.youtube.com/") && !strings.HasPrefix(lower, "m.youtube.com/") {
			return "", false
		}
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", false
	}
	var id string
	switch strings.ToLower(u.Hostname()) {
	case "youtu.be":
		id = strings.TrimPrefix(u.Path, "/")
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		if u.Path == "/watch" {
			id = u.Query().Get("v")
		} else {
			p := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(p) == 2 && (p[0] == "shorts" || p[0] == "embed" || p[0] == "live") {
				id = p[1]
			}
		}
	default:
		return "", false
	}
	return id, youtubeID.MatchString(id)
}

func youtubeRequest(command string) (string, bool) {
	payload := strings.TrimSpace(command)
	if strings.HasPrefix(strings.ToLower(payload), "play ") {
		payload = strings.TrimSpace(payload[5:])
	}
	if id, ok := youtubeURL(payload); ok {
		return id, true
	}
	if youtubeSuffix.MatchString(command) {
		term := strings.TrimSpace(youtubeSuffix.ReplaceAllString(command, ""))
		if strings.HasPrefix(strings.ToLower(term), "play ") {
			term = strings.TrimSpace(term[5:])
		}
		return term, true
	}
	if i := youtubePrefix.FindStringIndex(command); i != nil {
		return strings.TrimSpace(command[i[1]:]), true
	}
	return "", false
}

func lookupYoutube(ctx context.Context, query string) (string, error) {
	if id, ok := youtubeURL(query); ok {
		return id, nil
	}
	if query == "" {
		return "", fmt.Errorf("empty video search")
	}
	k := strings.ToLower(query)
	if id, ok := webCache.Load(k); ok {
		return id.(string), nil
	}
	body, err := webOpen(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(query))
	if err != nil {
		return "", err
	}
	defer body.Close()
	id, err := firstYouTubeResult(io.LimitReader(body, 3<<20))
	if err != nil {
		return "", err
	}
	if id == "" {
		return "", fmt.Errorf("no result")
	}
	count := 0
	webCache.Range(func(k, v any) bool { count++; return count < 120 })
	if count >= 120 {
		webCache.Clear()
	}
	webCache.Store(k, id)
	return id, nil
}

func firstYouTubeResult(body io.Reader) (string, error) {
	var data []byte
	buffer := make([]byte, 32<<10)
	for {
		n, err := body.Read(buffer)
		start := max(0, len(data)-256)
		data = append(data, buffer[:n]...)
		if match := resultID.FindSubmatch(data[start:]); match != nil {
			return string(match[1]), nil
		}
		if len(data) > 256 {
			copy(data, data[len(data)-256:])
			data = data[:256]
		}
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
	}
}

var questionPrefix = regexp.MustCompile(`(?i)^(what (is|are|was|were)|what['’]?s|who (is|was|are|were)|who['’]?s|where (is|was|are)|where['’]?s|when (is|was|did)|when['’]?s|how (do|does|did|is)|why (is|does|did)|tell me about|explain|define|answer)\s+`)
var askPrefix = regexp.MustCompile(`(?i)^ask[ ,:]+(?:jarvis[ ,:]+)?`)

func formatCalculation(value float64) string {
	return strconv.FormatFloat(value, 'g', 12, 64)
}

var mathLead = regexp.MustCompile(`(?i)^(?:(?:what(?: is| s|s| does)?|calculate|compute|how much is)\s+)`)
var mathTail = regexp.MustCompile(`(?i)\s*(?:=|equals|equal to|equal)\s*$`)

var smallNumberWord = regexp.MustCompile(`\b(zero|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty)\b`)
var spokenMathOperator = regexp.MustCompile(`\b(?:plus|minus|times|divided by|multiplied by)\b`)
var spokenNumberHomophone = regexp.MustCompile(`\b(?:to|too|for|won|ate|oh)\b`)
var spokenNumberValue = map[string]string{"to": "2", "too": "2", "for": "4", "won": "1", "ate": "8", "oh": "0"}
var smallNumberValue = map[string]string{
	"zero": "0", "one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
	"ten": "10", "eleven": "11", "twelve": "12", "thirteen": "13", "fourteen": "14", "fifteen": "15", "sixteen": "16", "seventeen": "17", "eighteen": "18", "nineteen": "19", "twenty": "20",
}

func calculate(question string) (float64, bool) {
	expr := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(question), "?!.")))
	expr = strings.TrimSpace(askPrefix.ReplaceAllString(expr, ""))
	expr = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(expr, "’", ""), "'", ""))
	expr = mathLead.ReplaceAllString(expr, "")
	expr = mathTail.ReplaceAllString(expr, "")
	if spokenMathOperator.MatchString(expr) {
		// Some recognizers keep only the final consonant of "what's".
		expr = strings.TrimPrefix(expr, "s ")
		expr = spokenNumberHomophone.ReplaceAllStringFunc(expr, func(word string) string { return spokenNumberValue[word] })
	}
	expr = smallNumberWord.ReplaceAllStringFunc(expr, func(word string) string { return smallNumberValue[word] })
	expr = strings.NewReplacer(" divided by ", " / ", " multiplied by ", " * ", " times ", " * ", " x ", " * ", " plus ", " + ", " minus ", " - ", "×", "*", "÷", "/", "−", "-").Replace(expr)
	if len(expr) > 90 || expr == "" || strings.Trim(expr, "0123456789+-*/.() \t") != "" {
		return 0, false
	}
	tree, err := parser.ParseExpr(expr)
	if err != nil {
		return 0, false
	}
	return evalNumber(tree)
}
func evalNumber(node ast.Expr) (float64, bool) {
	switch n := node.(type) {
	case *ast.BasicLit:
		v, e := strconv.ParseFloat(n.Value, 64)
		return v, e == nil
	case *ast.ParenExpr:
		return evalNumber(n.X)
	case *ast.UnaryExpr:
		v, ok := evalNumber(n.X)
		if n.Op == token.SUB {
			return -v, ok
		}
		return v, ok && n.Op == token.ADD
	case *ast.BinaryExpr:
		left, a := evalNumber(n.X)
		right, b := evalNumber(n.Y)
		if !a || !b {
			return 0, false
		}
		var value float64
		switch n.Op {
		case token.ADD:
			value = left + right
		case token.SUB:
			value = left - right
		case token.MUL:
			value = left * right
		case token.QUO:
			if right == 0 {
				return 0, false
			}
			value = left / right
		default:
			return 0, false
		}
		return value, !math.IsInf(value, 0) && !math.IsNaN(value)
	}
	return 0, false
}

var hasHindi = regexp.MustCompile("[ऀ-ॿ]")
var hindiTemp = regexp.MustCompile("(-?[0-9]+) degrees Celsius")
var hindiTimer = regexp.MustCompile("(?:^| )([0-9]+) (सेकंड|सेकेंड|मिनट|मिनिट|घंटे|घंटा)")
var hindiMath = regexp.MustCompile("^([0-9]+) (और|जोड़|प्लस|गुणा|भाग|माइनस|घटा) ([0-9]+)(?: |$)")
var hindiNums = strings.Fields("शून्य एक दो तीन चार पाँच छह सात आठ नौ दस ग्यारह बारह तेरह चौदह पंद्रह सोलह सत्रह अठारह उन्नीस बीस")

func hindiIntent(raw string) string {
	s := strings.Trim(strings.ToLower(raw), " ।?!.")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "कृपया "), "जार्विस ")
	if strings.HasPrefix(s, "play ") || strings.HasPrefix(s, "प्ले ") {
		return songIntent(s)
	}
	s = strings.NewReplacer("minutes", "मिनट", "minute", "मिनट", "timer", "टाइमर", "alarm", "अलार्म", "volume", "वॉल्यूम", "music", "म्यूजिक", "weather", "मौसम", "मिनट का टाइम लगाओ", "मिनट का टाइमर लगाओ").Replace(s)
	words := strings.Fields(strings.NewReplacer("पांच", "पाँच", "छः", "छह", "पन्द्रह", "पंद्रह").Replace(s))
	for i, w := range words {
		for j, n := range hindiNums {
			if w == n {
				words[i] = strconv.Itoa(j)
				break
			}
		}
	}
	nums := strings.Map(func(r rune) rune {
		if r >= '०' && r <= '९' {
			return r - '०' + '0'
		}
		return r
	}, strings.Join(words, " "))
	if m := hindiMath.FindStringSubmatch(nums); m != nil {
		return m[1] + " " + map[string]string{"और": "+", "जोड़": "+", "प्लस": "+", "गुणा": "*", "भाग": "/", "माइनस": "-", "घटा": "-"}[m[2]] + " " + m[3]
	}
	has := func(keys ...string) bool {
		for _, key := range keys {
			if strings.Contains(" "+s+" ", " "+key+" ") {
				return true
			}
		}
		return false
	}
	off := has("बंद", "हटाओ", "रद्द", "रोको", "कैंसिल")
	if has("टाइमर", "अलार्म") {
		if has("टाइमर") {
			if off {
				return "cancel timer"
			}
			if m := hindiTimer.FindStringSubmatch(nums); m != nil {
				units := map[string]string{"सेकंड": "seconds", "सेकेंड": "seconds", "मिनट": "minutes", "मिनिट": "minutes", "घंटे": "hours", "घंटा": "hours"}
				return "set timer for " + m[1] + " " + units[m[2]]
			}
			return "timer status"
		}
		if off {
			return "cancel alarm"
		}
		if m := regexp.MustCompile("(?:^| )([0-9]{1,2}(?::[0-9]{2})?) बजे").FindStringSubmatch(nums); m != nil {
			suffix := ""
			if has("सुबह") {
				suffix = " am"
			} else if has("शाम", "रात", "दोपहर") {
				suffix = " pm"
			}
			return "set alarm for " + m[1] + suffix
		}
		return "alarm status"
	}
	if !has("अगला", "अगली", "पिछला", "पिछली", "बंद", "रोको") && (strings.HasPrefix(s, "play ") || strings.HasPrefix(s, "प्ले ") || has("चलाओ", "बजाओ", "सुनाओ", "बजा दो", "चला दो")) {
		if result := songIntent(s); result != "" {
			return result
		}
	}
	if has("मौसम", "तापमान", "टेम्परेचर") {
		var location []string
		for _, w := range strings.Fields(s) {
			switch w {
			case "आज", "अभी", "आजकल", "मौसम", "तापमान", "टेम्परेचर", "का", "की", "में", "कैसा", "कितना", "है", "क्या", "बताओ", "मुझे", "के", "लिए", "यहाँ", "वहाँ":
				continue
			}
			location = append(location, w)
		}
		return strings.TrimSpace("weather " + strings.Join(location, " "))
	}
	if has("आवाज", "आवाज़", "वॉल्यूम", "साउंड") {
		if has("बढ़ाओ", "बढ़ा", "तेज", "तेज़") {
			return "volume up"
		}
		if has("कम", "घटा", "घटाओ", "धीमी") {
			return "volume down"
		}
		if off || has("म्यूट") {
			return "mute"
		}
		if has("चालू", "खोलो") {
			return "unmute"
		}
	}
	if has("अगला", "अगली", "नेक्स्ट") {
		return "next"
	}
	if has("पिछला", "पिछली") {
		return "previous"
	}
	if off && has("गाना", "संगीत", "वीडियो", "बंद करो", "म्यूजिक", "म्यूज़िक", "रोको") {
		return "stop"
	}
	if has("रुको", "पॉज", "पॉज़") {
		return "pause"
	}
	if has("जारी", "दोबारा", "फिर से", "चालू करो") {
		return "resume"
	}
	if has("यूट्यूब", "यू ट्यूब") && has("खोलो") {
		return "open youtube"
	}
	return songIntent(s)
}

func hindiResponse(text string) string {
	if hasHindi.MatchString(text) {
		return text
	}
	if n := hindiTemp.FindStringSubmatch(text); n != nil {
		return "अभी तापमान " + n[1] + " डिग्री सेल्सियस है।"
	}
	if strings.HasPrefix(text, "The answer is ") {
		return "जवाब है " + strings.TrimSuffix(strings.TrimPrefix(text, "The answer is "), ".") + "।"
	}
	for _, pair := range [][2]string{{"OK", "ठीक है।"}, {"Stopped.", "रोक दिया।"}, {"Paused.", "रोक दिया।"}, {"Resuming.", "फिर से चला रही हूँ।"}, {"Timer set for ", "टाइमर लगा दिया है।"}, {"Alarm set for ", "अलार्म लगा दिया है।"}, {"Timer canceled", "टाइमर हटा दिया है।"}, {"Alarm canceled", "अलार्म हटा दिया है।"}} {
		if strings.HasPrefix(text, pair[0]) {
			return pair[1]
		}
	}
	return text
}

// Restrict summaries to a subject requested by name. Don't read a random
// search result for a question that needs a specific fact.
func hindiFact(ctx context.Context, raw string) string {
	const miss = "मुझे इसका सही जवाब नहीं मिला।"
	s := strings.Trim(raw, " ।?!")
	for _, end := range []string{" क्या है", " कौन है", " कौन थे", " के बारे में बताओ", " किसे कहते हैं"} {
		if !strings.HasSuffix(s, end) {
			continue
		}
		topic := strings.TrimSpace(strings.TrimSuffix(s, end))
		if topic == "" || len([]rune(topic)) > 70 || strings.ContainsAny(topic, "/:") {
			return miss
		}
		raw, err := webGet(ctx, "https://hi.wikipedia.org/api/rest_v1/page/summary/"+url.PathEscape(strings.ReplaceAll(topic, " ", "_")), 64<<10)
		var result struct{ Extract, Type string }
		if err != nil || json.Unmarshal(raw, &result) != nil || result.Type == "disambiguation" {
			return miss
		}
		first, _, _ := strings.Cut(result.Extract, "।")
		if len([]rune(first)) > 240 || !hasHindi.MatchString(first) {
			return miss
		}
		return first + "।"
	}
	return miss
}
