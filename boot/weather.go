package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var weatherStart = regexp.MustCompile(`(?i)^(?:(?:what(?: is|['’]s|s)|how(?: is|['’]s|s)|get(?: me)?|retrieve|give me|tell me|show me|check) )?(?:the )?(?:current )?(?:weather(?: (?:updates?|report|conditions))?|temperature)(?: (.+))?$`)
var weatherEnd = regexp.MustCompile(`(?i)^(.+?) (?:current )?(?:weather(?: (?:updates?|report|conditions))?|temperature)$`)
var weatherNatural = regexp.MustCompile(`(?i)^(?:how (?:hot|cold|warm|windy|humid) (?:is it|is)|is it (?:raining|snowing|hot|cold)|what(?: is|['’]s) it like outside)\b(?: (.+))?$`)
var weatherTime = regexp.MustCompile(`(?i)(?:^|,? )(?:right now|now|today|at the moment)$`)
var weatherLocationPrefix = regexp.MustCompile(`(?i)^(?:like |(?:in|for|at|around) )+`)

func weatherLocation(command string) (string, bool) {
	command = strings.TrimSpace(strings.TrimRight(command, "?!., "))
	command = factPreamble.ReplaceAllString(command, "")
	if _, _, comparison := compareTopics(command); comparison {
		return "", false
	}
	command = strings.TrimSpace(weatherTime.ReplaceAllString(command, ""))
	for _, pattern := range []*regexp.Regexp{weatherStart, weatherNatural} {
		m := pattern.FindStringSubmatch(command)
		if m == nil {
			continue
		}
		location := strings.TrimSpace(weatherLocationPrefix.ReplaceAllString(m[1], ""))
		switch strings.ToLower(location) {
		case "like", "in", "for", "here", "near me", "outside", "my location":
			location = ""
		}
		return location, true
	}
	if m := weatherEnd.FindStringSubmatch(command); m != nil {
		location := strings.TrimSpace(m[1])
		key := strings.ToLower(location)
		if !strings.ContainsAny(location, "/:") && !strings.HasPrefix(key, "play ") &&
			!strings.HasPrefix(key, "watch ") && !strings.HasPrefix(key, "what ") &&
			!strings.HasPrefix(key, "why ") && !strings.HasPrefix(key, "how ") {
			return location, true
		}
	}
	return "", false
}

type weatherPlace struct {
	Name      string   `json:"name"`
	Region    string   `json:"admin1"`
	Country   string   `json:"country"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (p weatherPlace) label() string {
	parts := []string{p.Name}
	for _, name := range []string{p.Region, p.Country} {
		if name != "" && !equalTitle(parts[len(parts)-1], name) {
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, ", ")
}

var weatherConditions = map[int]string{
	0: "clear", 1: "mostly clear", 2: "partly cloudy", 3: "overcast",
	45: "fog", 48: "freezing fog", 51: "light drizzle", 53: "drizzle", 55: "heavy drizzle",
	56: "freezing drizzle", 57: "heavy freezing drizzle", 61: "light rain", 63: "rain", 65: "heavy rain",
	66: "freezing rain", 67: "heavy freezing rain", 71: "light snow", 73: "snow", 75: "heavy snow",
	77: "snow grains", 80: "light showers", 81: "showers", 82: "heavy showers",
	85: "snow showers", 86: "heavy snow showers", 95: "thunderstorms",
	96: "thunderstorms with hail", 97: "heavy thunderstorms", 99: "thunderstorms with heavy hail",
}

func geocodeWeather(ctx context.Context, name string) (weatherPlace, error) {
	query := url.Values{"name": {name}, "count": {"1"}, "language": {"en"}}
	raw, err := webGet(ctx, "https://geocoding-api.open-meteo.com/v1/search?"+query.Encode(), 32<<10)
	if err != nil {
		return weatherPlace{}, err
	}
	var places struct {
		Results []weatherPlace `json:"results"`
	}
	if err := json.Unmarshal(raw, &places); err != nil {
		return weatherPlace{}, err
	}
	if len(places.Results) == 0 {
		return weatherPlace{}, nil
	}
	return places.Results[0], nil
}

func findWeatherPlace(ctx context.Context, location string) (weatherPlace, error) {
	if name, qualifier, ok := strings.Cut(location, ","); ok {
		qualifier, _, _ = strings.Cut(qualifier, ",")
		return geocodeWeather(ctx, name+", "+strings.TrimPrefix(geographyName(strings.TrimSpace(qualifier)), "the "))
	}
	primary, err := geocodeWeather(ctx, location)
	if err != nil || equalTitle(primary.Name, location) {
		return primary, err
	}
	// Siri often omits the comma before a state or country. Try common qualifier lengths.
	words := strings.Fields(location)
	count := min(3, len(words)-1)
	results := make(chan weatherPlace, count)
	for split := len(words) - 1; split >= len(words)-count; split-- {
		city := strings.Join(words[:split], " ")
		region := strings.TrimPrefix(geographyName(strings.Join(words[split:], " ")), "the ")
		go func() {
			candidate, _ := geocodeWeather(ctx, city+", "+region)
			if candidate.Name != "" && (equalTitle(candidate.Name, city) || equalTitle(region, candidate.Region) || equalTitle(region, candidate.Country)) {
				results <- candidate
				return
			}
			results <- weatherPlace{}
		}()
	}
	for i := 0; i < count; i++ {
		if candidate := <-results; candidate.Name != "" {
			return candidate, nil
		}
	}
	return primary, nil
}

func currentWeather(ctx context.Context, location string) string {
	if location == "" {
		return "Which city should I check? Try saying weather in Delhi."
	}
	if len([]rune(location)) > 100 {
		return "Say the city name and, if needed, its state or country."
	}
	const unavailable = "I couldn't get current weather right now. Try again in a minute."
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	place, err := findWeatherPlace(ctx, location)
	if err != nil {
		return unavailable
	}
	if place.Name == "" {
		return "I couldn't find that location. Say the city, followed by its state or country."
	}
	if place.Latitude == nil || place.Longitude == nil {
		return unavailable
	}
	query := url.Values{
		"latitude":         {strconv.FormatFloat(*place.Latitude, 'f', 5, 64)},
		"longitude":        {strconv.FormatFloat(*place.Longitude, 'f', 5, 64)},
		"current":          {"temperature_2m,apparent_temperature,weather_code,relative_humidity_2m,wind_speed_10m"},
		"temperature_unit": {"celsius"},
		"wind_speed_unit":  {"kmh"},
	}
	raw, err := webGet(ctx, "https://api.open-meteo.com/v1/forecast?"+query.Encode(), 32<<10)
	var weather struct {
		Current struct {
			Temperature *float64 `json:"temperature_2m"`
			FeelsLike   *float64 `json:"apparent_temperature"`
			Condition   *int     `json:"weather_code"`
			Humidity    *float64 `json:"relative_humidity_2m"`
			Wind        *float64 `json:"wind_speed_10m"`
		} `json:"current"`
	}
	if err != nil || json.Unmarshal(raw, &weather) != nil || weather.Current.Temperature == nil {
		return unavailable
	}
	now := weather.Current
	reply := fmt.Sprintf("In %s, it's %.0f degrees Celsius", place.label(), *now.Temperature)
	if now.Condition != nil && weatherConditions[*now.Condition] != "" {
		reply += " and " + weatherConditions[*now.Condition]
	}
	reply += "."
	if now.FeelsLike != nil {
		reply += fmt.Sprintf(" Feels like %.0f degrees.", *now.FeelsLike)
	}
	if now.Humidity != nil {
		reply += fmt.Sprintf(" Humidity is %.0f percent.", *now.Humidity)
	}
	if now.Wind != nil {
		reply += fmt.Sprintf(" Wind is %.0f kilometers per hour.", *now.Wind)
	}
	return reply + " (Open-Meteo)"
}
