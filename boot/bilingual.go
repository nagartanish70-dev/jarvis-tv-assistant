package main

import "strings"

// Search spelling, not a translation. Preserve Latin tokens and word boundaries.
var devanagariSounds = map[rune]string{
	'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "n", 'च': "ch", 'छ': "chh", 'ज': "j", 'झ': "jh", 'ञ': "n",
	'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh", 'ण': "n", 'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n",
	'प': "p", 'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m", 'य': "y", 'र': "r", 'ल': "l", 'व': "v", 'श': "sh", 'ष': "sh", 'स': "s", 'ह': "h",
	'क़': "q", 'ख़': "kh", 'ग़': "gh", 'ज़': "z", 'ड़': "d", 'ढ़': "dh", 'फ़': "f",
}
var hindiVowels = map[rune]string{
	'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "i", 'उ': "u", 'ऊ': "oo", 'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au", 'ऋ': "ri",
	'ा': "aa", 'ि': "i", 'ी': "i", 'ु': "u", 'ू': "oo", 'े': "e", 'ै': "ai", 'ो': "o", 'ौ': "au", 'ृ': "ri", 'ॉ': "o", '्': "",
}

func romanSong(s string) string {
	if !hasHindi.MatchString(s) {
		return s
	}
	s = strings.NewReplacer("ज़", "ज़", "फ़", "फ़", "क़", "क़", "ड़", "ड़", "ख़", "ख़", "ग़", "ग़").Replace(s)
	var out strings.Builder
	rs := []rune(s)
	for i, c := range rs {
		if v, ok := devanagariSounds[c]; ok {
			out.WriteString(v)
			if i+1 < len(rs) {
				n := rs[i+1]
				if devanagariSounds[n] != "" || n == 'ं' || n == 'ँ' {
					out.WriteByte('a')
				}
			}
		} else if v, ok := hindiVowels[c]; ok {
			if c == 'ा' && (i+1 == len(rs) || rs[i+1] == ' ') {
				v = "a"
			}
			out.WriteString(v)
		} else if c == 'ं' || c == 'ँ' {
			out.WriteByte('n')
		} else if c >= '०' && c <= '९' {
			out.WriteRune(c - '०' + '0')
		} else if c != '़' {
			out.WriteRune(c)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

// Only strip command words at the edges. Internal particles can be part of the title.
func songIntent(s string) string {
	s = strings.NewReplacer("का गाना", "गाना", "की गाना", "गाना", "यू ट्यूब", "youtube", "यूट्यूब", "youtube", "स्पॉटिफाई", "spotify", "स्पॉटिफ़ाई", "spotify", "चला दो", "चलाओ", "बजा दो", "बजाओ", "लगा दो", "लगाओ", "सुना दो", "सुनाओ", "प्ले करो", "play", "प्ले", "play").Replace(s)
	youtube := false
	verb := false
	words := strings.Fields(s)
	trim := func(w string) bool {
		switch w {
		case "youtube", "वीडियो":
			youtube = true
			return true
		case "play", "चलाओ", "बजाओ", "सुनाओ", "दिखाओ", "लगाओ", "सुनाऊँ":
			verb = true
			return true
		case "spotify", "गाना", "गाने", "संगीत", "song", "मुझे", "please", "प्लीज", "पर", "on", "का", "की", "से", "को", "जरा", "ज़रा":
			return true
		}
		return false
	}
	for len(words) > 0 && trim(words[0]) {
		words = words[1:]
	}
	for len(words) > 0 && trim(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	if !verb {
		return ""
	}
	q := strings.Join(words, " ")
	if q == "" || q == "एक" {
		return "resume"
	}
	if youtube {
		return "play " + q + " on youtube"
	}
	return "play " + q
}
