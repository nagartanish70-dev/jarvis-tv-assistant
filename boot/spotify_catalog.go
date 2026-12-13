package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

type musicCredit struct {
	Title  string `json:"trackName"`
	Artist string `json:"artistName"`
	Album  string `json:"collectionName"`
}

var (
	alternateRecording = regexp.MustCompile(`(?i)\s*(?:[-–—]\s*|[\[(]\s*)(?:(?:[^()]+ )?(?:remix|remaster(?:ed)?|live|acoustic|slowed|sped[- ]up|karaoke|cover|tribute|instrumental|rework|edit|version|demo|radio edit|mashup))\b.*$`)
	creditedSuffix     = regexp.MustCompile(`(?i)\s*(?:[-–—]\s+from\s+.*|[\[(](?:from|feat\.?|featuring|ft\.?|with)\s+[^)\]]*[\])])\s*$`)
	recordingFormat    = regexp.MustCompile(`(?i)\s*[-–—]\s*(?:single|ep)\s*$`)
	artistSeparator    = regexp.MustCompile(`\s*(?:,|&|;|\bfeat\.?\b)\s*`)
)

func musicWords(raw string) string {
	raw = norm.NFD.String(strings.ToLower(raw))
	var b strings.Builder
	for _, r := range raw {
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r):
			b.WriteRune(r)
		case unicode.IsMark(r), r == '\'', r == '’':
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func musicTitle(raw string) string {
	return musicWords(creditedSuffix.ReplaceAllString(raw, ""))
}

func adjacentMusicWord(a, b string) bool {
	first, second := []rune(a), []rune(b)
	if len(first) > len(second) {
		first, second = second, first
	}
	if len(first) < 4 || len(second)-len(first) > 1 {
		return false
	}
	i := 0
	for i < len(first) && first[i] == second[i] {
		i++
	}
	if len(first) < len(second) {
		return string(first[i:]) == string(second[i+1:])
	}
	return i < len(first) && (string(first[i+1:]) == string(second[i+1:]) ||
		(i+1 < len(first) && first[i] == second[i+1] && first[i+1] == second[i] &&
			string(first[i+2:]) == string(second[i+2:])))
}

// Long vowels in Romanized names have several common spellings. Require
// multiple words and agreement across the whole title, including consonants.
var shortVowels = strings.NewReplacer("aa", "a", "ee", "i", "ii", "i", "oo", "u", "uu", "u")

func sameVowels(a, b string) bool {
	if len(a) < 7 || len(b) < 7 || !strings.Contains(a, " ") || !strings.Contains(b, " ") {
		return false
	}
	x, y := shortVowels.Replace(a), shortVowels.Replace(b)
	if x == a && y == b {
		return false
	}
	// व can be written either v or w.
	folded := strings.NewReplacer(" ", "", "w", "v")
	return folded.Replace(x) == folded.Replace(y)
}

// The decoder can attach the opening syllable of one word to the
// previous word. Compare the entire sound sequence, never just a prefix.
func joinedSound(s string) string {
	if strings.HasSuffix(s, "ay") {
		s = strings.TrimSuffix(s, "ay") + "e"
	}
	s = shortVowels.Replace(strings.ReplaceAll(s, " ", ""))
	var out strings.Builder
	var last rune
	for _, c := range s {
		if c < 'a' || c > 'z' {
			return ""
		}
		if c != last {
			out.WriteRune(c)
		}
		last = c
	}
	return out.String()
}

func shiftedTitle(a, b string) bool {
	if !strings.Contains(a, " ") || !strings.Contains(b, " ") {
		return false
	}
	k := joinedSound(a)
	return len(k) >= 8 && k == joinedSound(b)
}

// A bounded set of alternate queries. All returned titles must still
// match the original reading and any explicitly requested artist.
func alternateSpellings(t string) []string {
	if len(t) > 70 || len(joinedSound(t)) < 8 || !strings.Contains(t, " ") {
		return nil
	}
	var out []string
	add := func(q string) {
		if q != t && shiftedTitle(t, q) {
			for _, x := range out {
				if x == q {
					return
				}
			}
			out = append(out, q)
		}
	}
	base := t
	if strings.HasSuffix(t, "ay") {
		base = strings.TrimSuffix(t, "ay") + "e"
		add(base)
	}
	words := strings.Fields(base)
	if len(words) == 2 {
		a, b := words[0], words[1]
		for _, n := range []int{2, 1} {
			if len(a) >= n+3 && strings.ContainsRune("aeiou", rune(a[len(a)-n])) {
				add(a[:len(a)-n] + " " + a[len(a)-n:] + b)
			}
			if len(b) >= n+3 && strings.ContainsRune("aeiou", rune(b[n])) {
				add(a + b[:n] + " " + b[n:])
			}
		}
	}
	return out[:min(2, len(out))]
}
func titleFit(asked, candidate string) int {
	ask, got := musicTitle(asked), musicTitle(candidate)
	if ask == "" || got == "" {
		return 0
	}
	if ask == got {
		return 30
	}
	ask = strings.TrimPrefix(ask, "the ")
	got = strings.TrimPrefix(got, "the ")
	ask = strings.TrimPrefix(ask, "a ")
	got = strings.TrimPrefix(got, "a ")
	if ask == got {
		return 27
	}
	if shiftedTitle(ask, got) {
		return 24
	}
	if sameVowels(ask, got) {
		return 25
	}
	a, b := strings.Fields(ask), strings.Fields(got)
	// Compare with current catalogue results only. Allow split words
	// and a single transcription error in longer names.
	left, right := strings.Join(a, ""), strings.Join(b, "")
	if len([]rune(left)) >= 6 && left == right {
		return 26
	}
	if len([]rune(left)) >= 7 && len([]rune(right)) >= 7 && adjacentMusicWord(left, right) {
		return 21
	}
	if len(a) < 2 || len(a) != len(b) {
		return 0
	}
	differences := 0
	for i, word := range a {
		if word == b[i] {
			continue
		}
		if differences != 0 || !adjacentMusicWord(word, b[i]) {
			return 0
		}
		differences++
	}
	return 22
}

var subtitlePattern = regexp.MustCompile(`^(.+?)\s+[\[(]([^()\[\]]+)[\])]\s*$`)
var numberedVersion = regexp.MustCompile(`(?i)\b(part|pt|vol|volume|mix|dub|reprise|ii|iii|iv|[0-9]+)\b`)

// A spoken title can omit a parenthetical subtitle when the artist
// corroborates it, or end midway through that same subtitle.
func subtitleFit(title, candidate string, credited bool) bool {
	m := subtitlePattern.FindStringSubmatch(creditedSuffix.ReplaceAllString(candidate, ""))
	if m == nil || alternateRecording.MatchString(candidate) || numberedVersion.MatchString(m[2]) {
		return false
	}
	ask, base := musicWords(title), musicWords(m[1])
	compact := strings.ReplaceAll(base, " ", "")
	if len([]rune(compact)) < 5 {
		return false
	}
	if credited && strings.ReplaceAll(ask, " ", "") == compact {
		return true
	}
	return strings.HasPrefix(ask, base+" ") && strings.HasPrefix(musicTitle(candidate)+" ", ask+" ")
}

func artistContains(credit, requested string) bool {
	haystack, needle := " "+musicWords(credit)+" ", musicWords(requested)
	if needle == "" {
		return false
	}
	if strings.Contains(haystack, " "+needle+" ") {
		return true
	}
	compact := strings.ReplaceAll(needle, " ", "")
	if len([]rune(compact)) >= 6 {
		for _, part := range artistSeparator.Split(credit, -1) {
			if strings.ReplaceAll(musicWords(part), " ", "") == compact {
				return true
			}
		}
	}
	return false
}

func musicRequest(raw string) (string, string) {
	title, artist, _ := strings.Cut(raw, " by ")
	return strings.TrimSpace(title), strings.TrimSpace(artist)
}

func trackSearchFit(raw string, track musicCredit) int {
	title, artist := musicRequest(raw)
	if artist != "" && !artistContains(track.Artist, artist) {
		return 0
	}
	if alternateRecording.MatchString(track.Title) && !alternateRecording.MatchString(title) &&
		musicWords(title) != musicWords(track.Title) {
		return 0
	}
	fit := titleFit(title, track.Title)
	if fit == 0 && subtitleFit(title, track.Title, artist != "") {
		fit = 23
	}
	if fit == 0 && artist == "" {
		// A spoken title followed by an unnamed artist should also match.
		titleWords := strings.Fields(musicWords(title))
		n := len(strings.Fields(musicTitle(track.Title)))
		for split := max(1, n-1); split <= min(n+1, len(titleWords)-1); split++ {
			if artistContains(track.Artist, strings.Join(titleWords[split:], " ")) {
				fit = max(fit, titleFit(strings.Join(titleWords[:split], " "), track.Title))
			}
		}
	}
	return fit
}

func artistVariants(artist string) []string {
	parts := artistSeparator.Split(artist, -1)
	aliases := append([]string(nil), parts...)
	for i, part := range parts {
		aliases[i] = strings.TrimSpace(part)
		if len(aliases) > 1 && strings.HasSuffix(aliases[i], " Music") {
			aliases[i] = strings.TrimSuffix(aliases[i], " Music")
		}
	}
	choices := []string{artist}
	if joined := strings.Join(aliases, " & "); joined != artist {
		choices = append(choices, joined)
	}
	return choices
}

func appleSongs(ctx context.Context, raw string) []musicCredit {
	return catalogQuery(ctx, raw, raw)
}
func catalogCandidates(ctx context.Context, queryText string) []musicCredit {
	title, artist := musicRequest(queryText)
	query := url.Values{"entity": {"song"}, "country": {"IN"}, "limit": {"10"}, "term": {strings.TrimSpace(title + " " + artist)}}
	data, err := webGet(ctx, "https://itunes.apple.com/search?"+query.Encode(), 96<<10)
	var response struct {
		Results []musicCredit `json:"results"`
	}
	if err != nil || json.Unmarshal(data, &response) != nil {
		return nil
	}
	return response.Results
}
func catalogQuery(ctx context.Context, raw, queryText string) []musicCredit {
	return rankCandidates(raw, catalogCandidates(ctx, queryText))
}
func rankCandidates(raw string, candidates []musicCredit) []musicCredit {
	type rankedCredit struct {
		track musicCredit
		score int
	}
	var ranked []rankedCredit
	for i, track := range candidates {
		fit := trackSearchFit(raw, track)
		if track.Artist != "" && track.Title != "" && fit > 0 {
			track.Album = recordingFormat.ReplaceAllString(track.Album, "")
			// Keep catalogue relevance when a highly ranked result differs by one sound.
			ranked = append(ranked, rankedCredit{track, fit - i*3})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	selection := make([]musicCredit, 0, len(ranked))
	for _, candidate := range ranked {
		selection = append(selection, candidate.track)
	}
	return selection
}

func lookupSpotifyIDs(ctx context.Context, track musicCredit, artist string) []string {
	query := url.Values{"track_name": {track.Title}, "artist_name": {artist}, "release_name": {track.Album}}
	data, err := webGet(ctx, "https://labs.api.listenbrainz.org/spotify-id-from-metadata/json?"+query.Encode(), 32<<10)
	var response []struct {
		IDs []string `json:"spotify_track_ids"`
	}
	if err != nil || json.Unmarshal(data, &response) != nil || len(response) == 0 {
		return nil
	}
	return response[0].IDs
}

type spotifyPageTrack struct {
	musicCredit
	song bool
}

func publicSpotifyTrack(ctx context.Context, id string) spotifyPageTrack {
	if !trackIdPattern.MatchString(id) {
		return spotifyPageTrack{}
	}
	body, err := webOpen(ctx, "https://open.spotify.com/track/"+id)
	if err != nil {
		return spotifyPageTrack{}
	}
	defer body.Close()
	var track spotifyPageTrack
	tokenizer := html.NewTokenizer(io.LimitReader(body, 120<<10))
	for tokenType := tokenizer.Next(); tokenType != html.ErrorToken; tokenType = tokenizer.Next() {
		if tokenType != html.StartTagToken && tokenType != html.SelfClosingTagToken {
			continue
		}
		token := tokenizer.Token()
		if token.Data == "body" {
			break
		}
		if token.Data != "meta" {
			continue
		}
		var key, content string
		for _, attr := range token.Attr {
			switch attr.Key {
			case "name", "property":
				key = attr.Val
			case "content":
				content = attr.Val
			}
		}
		switch key {
		case "og:title":
			track.Title = content
		case "music:musician_description":
			track.Artist = content
		case "og:description":
			parts := strings.Split(content, " · ")
			if len(parts) >= 3 && parts[2] == "Song" {
				track.song = true
				track.Album = parts[1]
			}
		}
		if track.Title != "" && track.Artist != "" && track.song {
			break
		}
	}
	return track
}

func verifiedCatalogID(ctx context.Context, track musicCredit, raw string, ids []string) string {
	ids = ids[:min(len(ids), 6)]
	result := make(chan spotifyPageTrack, len(ids))
	for _, id := range ids {
		go func() {
			page := publicSpotifyTrack(ctx, id)
			if page.song && trackSearchFit(raw, page.musicCredit) > 0 && titleFit(track.Title, page.Title) >= 27 {
				for _, credit := range artistVariants(track.Artist) {
					compatible := true
					for _, one := range artistSeparator.Split(credit, -1) {
						if !artistContains(page.Artist, one) {
							compatible = false
							break
						}
					}
					if compatible {
						page.Title = id
						result <- page
						return
					}
				}
			}
			result <- spotifyPageTrack{}
		}()
	}
	fallback := ""
	for range ids {
		page := <-result
		if page.Title == "" {
			continue
		}
		if musicWords(page.Album) == musicWords(track.Album) {
			return page.Title
		}
		if fallback == "" {
			fallback = page.Title
		}
	}
	return fallback
}

type cachedSpotifyTrack struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Expires time.Time `json:"expires"`
}

var spotifyCatalogCache = struct {
	sync.Mutex
	tracks map[string]cachedSpotifyTrack
}{tracks: make(map[string]cachedSpotifyTrack)}

const catalogCacheFile = "verified-spotify-cache.json"

var loadSpotifyCache sync.Once

func cachedSpotify(raw string) cachedSpotifyTrack {
	loadSpotifyCache.Do(func() {
		if os.Getenv("TV_APP") != "1" {
			return
		}
		file, err := os.Open(catalogCacheFile)
		if err != nil {
			return
		}
		defer file.Close()
		var tracks map[string]cachedSpotifyTrack
		if json.NewDecoder(io.LimitReader(file, 30<<10)).Decode(&tracks) == nil && len(tracks) <= 80 {
			for query, match := range tracks {
				if trackIdPattern.MatchString(match.ID) && time.Now().Before(match.Expires) {
					spotifyCatalogCache.tracks[query] = match
				}
			}
		}
	})
	spotifyCatalogCache.Lock()
	defer spotifyCatalogCache.Unlock()
	return spotifyCatalogCache.tracks[raw]
}

func rememberSpotifyMatch(raw string, match cachedSpotifyTrack) {
	spotifyCatalogCache.Lock()
	defer spotifyCatalogCache.Unlock()
	if len(spotifyCatalogCache.tracks) >= 80 {
		for key, previous := range spotifyCatalogCache.tracks {
			if time.Now().After(previous.Expires) {
				delete(spotifyCatalogCache.tracks, key)
			}
		}
		if len(spotifyCatalogCache.tracks) >= 80 {
			for key := range spotifyCatalogCache.tracks {
				delete(spotifyCatalogCache.tracks, key)
				break
			}
		}
	}
	spotifyCatalogCache.tracks[raw] = match
	if os.Getenv("TV_APP") != "1" {
		return
	}
	if data, err := json.Marshal(spotifyCatalogCache.tracks); err == nil {
		if os.WriteFile(catalogCacheFile+".tmp", data, 0600) == nil {
			_ = os.Rename(catalogCacheFile+".tmp", catalogCacheFile)
		}
	}
}

func spotifyRecordingID(ctx context.Context, track musicCredit, raw string) string {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	artists := artistVariants(track.Artist)
	results := make(chan string, len(artists)*2)
	for _, artist := range artists {
		go func() {
			results <- verifiedCatalogID(ctx, track, raw, lookupSpotifyIDs(ctx, track, artist))
		}()
	}
	// A Spotify reissue can have a different album name from the source catalog.
	// Keep the same title and artist verification even when searching without it.
	withoutAlbum := track
	withoutAlbum.Album = ""
	for _, artist := range artists {
		go func() {
			results <- verifiedCatalogID(ctx, track, raw, lookupSpotifyIDs(ctx, withoutAlbum, artist))
		}()
	}
	for i := 0; i < len(artists)*2; i++ {
		select {
		case id := <-results:
			if id != "" {
				return id
			}
		case <-ctx.Done():
			return ""
		}
	}
	return ""
}

// Use actual catalogue credits, never a fixed spelling table. Require a
// distinctive name and a unique credit for the requested title. The result
// still has to pass the normal Spotify metadata and version checks.
func recoverArtist(raw string, candidates []musicCredit) (string, []musicCredit) {
	title, artist := musicRequest(raw)
	heard := strings.ReplaceAll(musicWords(artist), " ", "")
	if len([]rune(heard)) < 7 || len(strings.Fields(artist)) < 2 || len([]rune(musicWords(title))) < 5 {
		return raw, nil
	}
	var choices []musicCredit
	match := ""
	for _, track := range candidates {
		if !subtitleFit(title, track.Title, true) && (titleFit(title, track.Title) < 27 || trackSearchFit(title, track) == 0) {
			continue
		}
		for _, credit := range artistSeparator.Split(track.Artist, -1) {
			name := musicWords(credit)
			compact := strings.ReplaceAll(name, " ", "")
			if len([]rune(compact)) < 7 {
				continue
			}
			sameSound := len(voiceSound(compact)) >= 5 && voiceSound(compact) == voiceSound(heard) && len(compact) <= len(heard)+2 && len(heard) <= len(compact)+2
			if compact != heard && !sameSound && !adjacentMusicWord(heard, compact) {
				continue
			}
			if match != "" && match != name {
				return raw, nil
			}
			match = name
			track.Album = recordingFormat.ReplaceAllString(track.Album, "")
			choices = append(choices, track)
			break
		}
	}
	if match == "" {
		return raw, nil
	}
	return title + " by " + match, choices
}

// Both local decoders must agree on the title and have similar first
// artist syllables. Use this hint only to request real catalogue credits.
func bilingualCredit(raw, alt string) (string, string) {
	title, artist := musicRequest(raw)
	a := strings.Fields(musicWords(artist))
	sound := voiceSound(title)
	if len(a) != 2 || len(sound) < 4 {
		return "", ""
	}
	for _, line := range strings.Split(alt, "\n") {
		if !hasHindi.MatchString(line) {
			continue
		}
		words := strings.Fields(musicWords(romanSong(strings.ReplaceAll(line, " बाय ", " "))))
		n := len(words) - 2
		if n < 1 || voiceSound(strings.Join(words[:n], " ")) != sound {
			continue
		}
		first := words[n]
		if len(first) < 5 || len(a[0]) < 5 || voiceSound(first[1:]) != voiceSound(a[0][1:]) && !adjacentMusicWord(first, a[0]) {
			continue
		}
		return first, voiceSound(words[n+1])
	}
	return "", ""
}

func corroboratedArtist(title, first, tail string, candidates []musicCredit) (string, []musicCredit) {
	var hits []musicCredit
	name := ""
	if len(tail) < 2 {
		return "", nil
	}
	for _, track := range candidates {
		if alternateRecording.MatchString(track.Title) || titleFit(title, track.Title) < 26 && !subtitleFit(title, track.Title, true) {
			continue
		}
		for _, part := range artistSeparator.Split(track.Artist, -1) {
			credit := musicWords(part)
			words := strings.Fields(credit)
			if len(words) != 2 || words[0] != first {
				continue
			}
			ending := voiceSound(words[1])
			if ending != tail && !(len(ending) == len(tail)+1 && strings.HasSuffix(ending, tail)) {
				continue
			}
			if name != "" && name != credit {
				return "", nil
			}
			name = credit
			track.Album = recordingFormat.ReplaceAllString(track.Album, "")
			hits = append(hits, track)
		}
	}
	if name == "" {
		return "", nil
	}
	return title + " by " + name, hits
}

// When a mic splits one word into several, look for dictionary spellings
// with identical consonants. Never route these guesses directly to playback.
//
//go:embed spoken_words.txt
var spokenWords string

func joinedSpellings(title string) []string {
	if len(strings.Fields(title)) < 2 || len(title) > 22 {
		return nil
	}
	var key strings.Builder
	var last rune
	for _, c := range title {
		if c == ' ' || strings.ContainsRune("aeiou", c) {
			continue
		}
		if c < 'a' || c > 'z' {
			return nil
		}
		if c != last {
			key.WriteRune(c)
		}
		last = c
	}
	if key.Len() < 5 {
		return nil
	}
	_, rest, ok := strings.Cut(spokenWords, "\n"+key.String()+" ")
	if !ok {
		return nil
	}
	line, _, _ := strings.Cut(rest, "\n")
	return strings.Fields(line)
}

// Restrict relaxed credit comparisons to the final word in a multiword
// artist name. Require the entire prefix and a common consonant sequence.
func closeCredit(heard, actual string) bool {
	a, b := strings.Fields(musicWords(heard)), strings.Fields(musicWords(actual))
	n := len(a) - 1
	if n < 1 || len(b) != len(a) || strings.Join(a[:n], " ") != strings.Join(b[:n], " ") || len(a[n]) < 6 || len(b[n]) < 6 {
		return false
	}
	fold := func(w string) string {
		s := voiceSound(w)
		s = strings.ReplaceAll(s, "w", "b")
		if strings.HasSuffix(s, "nd") {
			return strings.TrimSuffix(s, "d")
		}
		return s
	}
	return len(fold(a[n])) >= 3 && fold(a[n]) == fold(b[n]) && len(a[n]) <= len(b[n])+2 && len(b[n]) <= len(a[n])+2
}

func spokenCreditMatch(artist string, groups map[string][]musicCredit) (string, []musicCredit) {
	var hits []musicCredit
	found := ""
	for title, tracks := range groups {
		for _, track := range tracks {
			if musicTitle(track.Title) != musicWords(title) || alternateRecording.MatchString(track.Title) {
				continue
			}
			for _, credit := range artistSeparator.Split(track.Artist, -1) {
				if musicWords(credit) != musicWords(artist) && !closeCredit(artist, credit) {
					continue
				}
				q := title + " by " + musicWords(credit)
				if found != "" && q != found {
					return "", nil
				}
				found = q
				track.Album = recordingFormat.ReplaceAllString(track.Album, "")
				hits = append(hits, track)
			}
		}
	}
	return found, hits
}

func recoverSpokenCredit(ctx context.Context, raw string) (string, []musicCredit) {
	title, artist := musicRequest(raw)
	if artist == "" {
		fields := strings.Fields(raw)
		if len(fields) < 3 {
			return "", nil
		}
		title, artist = strings.Join(fields[:len(fields)-2], " "), strings.Join(fields[len(fields)-2:], " ")
	}
	if len(title) < 6 || len(strings.Fields(artist)) < 2 {
		return "", nil
	}
	titles := append([]string{title}, joinedSpellings(title)...)
	type result struct {
		title  string
		tracks []musicCredit
	}
	ch := make(chan result, len(titles))
	for _, t := range titles {
		go func(t string) { ch <- result{t, catalogCandidates(ctx, t)} }(t)
	}
	groups := map[string][]musicCredit{}
	for range titles {
		select {
		case item := <-ch:
			groups[item.title] = item.tracks
		case <-ctx.Done():
			return "", nil
		}
	}
	if corrected, hits := recoverArtist(title+" by "+artist, groups[title]); len(hits) > 0 {
		return corrected, hits
	}
	return spokenCreditMatch(artist, groups)
}

type voiceMusicRetry struct{}

// A short fragment can be a real but unrelated song. On mic input only,
// verify a much longer second reading before accepting the fragment.
func longerReading(ctx context.Context, raw string) (Song, bool) {
	alt, ok := ctx.Value(voiceMusicRetry{}).(string)
	if !ok || len(strings.Fields(raw)) != 1 || len(raw) > 6 {
		return Song{}, false
	}
	for _, candidate := range strings.SplitN(alt, "\n", 2) {
		if !hasHindi.MatchString(candidate) || len(strings.Fields(candidate)) < 2 {
			continue
		}
		if len(strings.ReplaceAll(romanSong(candidate), " ", "")) < max(8, len(raw)+4) {
			continue
		}
		return trySpokenTitle(ctx, raw, candidate)
	}
	return Song{}, false
}

func retryMusic(ctx context.Context, raw string) (Song, bool) {
	alt, local := ctx.Value(voiceMusicRetry{}).(string)
	if !local {
		return Song{}, false
	}

	options := strings.SplitN(alt, "\n", 2)
	// On a failed primary search, give a multiword Hindi reading priority
	// over another guess from the same English recognizer.
	if len(options) == 2 && !strings.Contains(options[0], " by ") && hasHindi.MatchString(options[1]) && len(strings.Fields(options[1])) >= 2 {
		options[0], options[1] = options[1], options[0]
	}
	for _, option := range options {
		if result, ok := trySpokenTitle(ctx, raw, option); ok {
			return result, true
		}
	}
	return Song{}, false
}
func trySpokenTitle(ctx context.Context, raw, alt string) (Song, bool) {
	if hasHindi.MatchString(alt) {
		if mapped := songIntent(alt); strings.HasPrefix(mapped, "play ") && !strings.HasSuffix(mapped, " on youtube") {
			alt = strings.TrimPrefix(mapped, "play ")
		}
		alt = strings.ReplaceAll(alt, " बाय ", " by ")
	}
	alt = strings.TrimSpace(strings.ToLower(romanSong(alt)))
	if _, artist := musicRequest(raw); artist != "" && alt != "" {
		_, other := musicRequest(alt)
		if other == "" {
			alt += " by " + artist
		} else if musicWords(artist) != musicWords(other) {
			return Song{}, false
		}
	}
	if alt != "" && alt != raw && !strings.ContainsAny(alt, "/:") && !strings.Contains(alt, "youtube") {

		if hit := cachedSpotify(alt); time.Now().Before(hit.Expires) {
			return Song{hit.Title, "Spotify TV", "spotify:track:" + hit.ID}, true
		}
		// Resolve as music metadata only. Never execute a second command.
		sub, cancel := context.WithTimeout(context.WithValue(ctx, voiceMusicRetry{}, false), 4*time.Second)
		result := resolveSpotifySearch(sub, Song{alt, "Spotify TV", "spotify:search:" + url.PathEscape(alt)})
		cancel()
		if result.URL != "spotify:search:"+url.PathEscape(alt) || result.Source == "Spotify catalog search" {
			result.Source = "Spotify TV"
			return result, true
		}
	}
	return Song{}, false
}

func resolveSpotifySearch(ctx context.Context, song Song) Song {
	raw, ok := strings.CutPrefix(song.URL, "spotify:search:")
	if !ok {
		return song
	}
	raw, err := url.PathUnescape(raw)
	if err != nil || raw == "" {
		return song
	}
	if recovered, ok := longerReading(ctx, raw); ok {
		return recovered
	}
	if hit := cachedSpotify(raw); time.Now().Before(hit.Expires) {
		song.Title = hit.Title
		song.URL = "spotify:track:" + hit.ID
		return song
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	candidates := catalogCandidates(ctx, raw)
	tracks := rankCandidates(raw, candidates)
	// Retry the live catalogue with shorter vowel spellings if the original
	// spelling returned nothing. Still verify against the original phrase.
	if len(tracks) == 0 && ctx.Err() == nil {
		t, a := musicRequest(raw)
		shorter := shortVowels.Replace(t)
		if shorter != t && sameVowels(t, shorter) {
			if a != "" {
				shorter += " by " + a
			}
			for _, candidate := range appleSongs(ctx, shorter) {
				if trackSearchFit(raw, candidate) > 0 {
					tracks = append(tracks, candidate)
				}
			}
		}
	}
	if len(tracks) == 0 && ctx.Err() == nil {
		title, artist := musicRequest(raw)
		for _, q := range alternateSpellings(title) {
			if artist != "" {
				q += " by " + artist
			}
			candidates := catalogQuery(ctx, raw, q)
			if len(candidates) == 0 {
				continue
			}
			// Do not choose between distinct spellings on a tie.
			name := musicTitle(candidates[0].Title)
			ambiguous := false
			for _, c := range candidates[1:] {
				if musicTitle(c.Title) != name && titleFit(title, c.Title) == titleFit(title, name) {
					ambiguous = true
					break
				}
			}
			if !ambiguous {
				tracks = candidates
				break
			}
		}
	}
	verifiedQuery := raw
	if title, artist := musicRequest(raw); len(tracks) == 0 && len(strings.Fields(artist)) >= 2 && ctx.Err() == nil {
		verifiedQuery, tracks = recoverArtist(raw, candidates)
		if alt, ok := ctx.Value(voiceMusicRetry{}).(string); ok && len(tracks) == 0 {
			if first, tail := bilingualCredit(raw, alt); first != "" {
				if q, list := corroboratedArtist(title, first, tail, catalogCandidates(ctx, title+" by "+first)); len(list) > 0 {
					verifiedQuery, tracks = q, list
				}
			}
		}
		if _, mic := ctx.Value(voiceMusicRetry{}).(string); len(tracks) == 0 && !mic {
			verifiedQuery, tracks = recoverArtist(raw, catalogCandidates(ctx, title))
		}
	}
	if _, mic := ctx.Value(voiceMusicRetry{}).(string); mic && len(tracks) == 0 && ctx.Err() == nil {
		if q, list := recoverSpokenCredit(ctx, raw); len(list) > 0 {
			verifiedQuery, tracks = q, list
		}
	}
	for _, track := range tracks[:min(len(tracks), 2)] {
		if id := spotifyRecordingID(ctx, track, verifiedQuery); id != "" {
			rememberSpotifyMatch(raw, cachedSpotifyTrack{id, track.Title, time.Now().Add(24 * time.Hour)})
			song.Title, song.URL = track.Title, "spotify:track:"+id
			return song
		}
	}
	// Keep the corrected title and artist for TV search if ID lookup failed.
	// Never replace an exact primary credit with a speculative second decode.
	if len(tracks) > 0 {
		if _, alternate := ctx.Value(voiceMusicRetry{}).(bool); alternate {
			song.Source = "Spotify catalog search"
		}
		title, artist := musicRequest(verifiedQuery)
		canonical := musicTitle(tracks[0].Title)
		if canonical != "" && trackSearchFit(verifiedQuery, tracks[0]) > 0 && (canonical != musicWords(title) || raw != verifiedQuery) {
			if artist != "" {
				canonical += " by " + artist
			}
			if len(canonical) <= 160 {
				song.URL = "spotify:search:" + url.PathEscape(canonical)
			}
		}
		return song
	}
	if recovered, ok := retryMusic(ctx, raw); ok {
		return recovered
	}
	return song
}

func spotifySearchCached(song Song) bool {
	raw, ok := strings.CutPrefix(song.URL, "spotify:search:")
	if !ok {
		return false
	}
	raw, err := url.PathUnescape(raw)
	return err == nil && time.Now().Before(cachedSpotify(raw).Expires)
}

// Both HTTP listeners use this path, including repeated phrases from speech decoding.
func collapseVoiceLoop(text string) string {
	words := strings.Fields(text)
	for n := 2; n*2 <= len(words); n++ {
		if len(words) < 3*n && !questionBeginning.MatchString(text) && !strings.EqualFold(words[0], "play") && !strings.ContainsAny(words[0], "0123456789") {
			continue
		}
		repeated := true
		for i := n; i < len(words); i++ {
			if !strings.EqualFold(words[i], words[i%n]) {
				repeated = false
				break
			}
		}
		if repeated {
			return strings.Join(words[:n], " ")
		}
	}
	if strings.HasPrefix(strings.ToLower(text), "play ") {
		rest := strings.ToLower(text)
		if i := strings.Index(rest[5:], " play "); i > 0 && strings.HasPrefix(rest[i+6:], rest[:i+5]) {
			return text[:i+5]
		}
	}
	return text
}

var softC = regexp.MustCompile("c([eiy])")

func voiceSound(title string) string {
	s := softC.ReplaceAllString(strings.ReplaceAll(musicWords(title), "th", "d"), "s$1")
	var out strings.Builder
	var last rune
	for _, r := range s {
		if r == 'c' {
			r = 'k'
		}
		if !strings.ContainsRune("bcdfghjklmnpqrstvwxyz0123456789", r) || r == last {
			continue
		}
		out.WriteRune(r)
		last = r
	}
	return out.String()
}

// Keep titles out of the command grammar. Only normalize the verb.
var spokenPlay = regexp.MustCompile("^(?:play|plays|played|playing|plain)[,.:]? +")

func sharedMusicCommand(command string) string {
	s := wordCommand(command)
	if strings.Contains(s, "/") || strings.Contains(s, "spotify:") || strings.HasPrefix(s, "play ") {
		return command
	}
	if loc := spokenPlay.FindStringIndex(s); loc != nil {
		return "play " + s[loc[1]:]
	}
	return command
}
