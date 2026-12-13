package main

import "testing"

func TestMixedVoice(t *testing.T) {
	for input, want := range map[string]string{
		"play दो दिल": "play दो दिल",
		"spotify पर नदी की धुन बजा दो": "play नदी की धुन",
		"मुझे दिन का सपना सुनाओ":       "play दिन का सपना",
		"प्ले मेरा मन":                 "play मेरा मन",
		"play दिल by artist":           "play दिल by artist",
		"volume कम करो":                "volume down",
		"music बंद कर दो":              "stop",
		"पाँच minutes का timer लगाओ":   "set timer for 5 minutes",
		"मौसम गाना चलाओ":               "play मौसम",
		"बारिश की धुन चलाओ":            "play बारिश की धुन",
		"दिल की धुन youtube पर चलाओ":   "play दिल की धुन on youtube",
	} {
		if got := hindiIntent(input); got != want {
			t.Errorf("%s => %s want %s", input, got, want)
		}
	}
	for input, want := range map[string]string{"दिल की धुन": "dil ki dhun", "बारिश by singer": "baarish by singer", "new english title": "new english title"} {
		if got := romanSong(input); got != want {
			t.Errorf("%s => %s want %s", input, got, want)
		}
	}
}
