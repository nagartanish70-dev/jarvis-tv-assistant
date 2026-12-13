package main

import "testing"

func TestClockIntent(t *testing.T) {
	for _, test := range []struct{ input, action string }{
		{"set a timer for five minutes", "after,timer,300"},
		{"three-minute timer", "after,timer,180"},
		{"timer 1 minute 30 seconds", "after,timer,90"},
		{"timer for half an hour", "after,timer,1800"},
		{"wake me up tomorrow at seven thirty a.m.", "at,alarm,7,30,tomorrow"},
		{"alarm for 19:05", "at,alarm,19,5,next"},
		{"alarm at noon today", "at,alarm,12,0,today"},
		{"7 am alarm", "at,alarm,7,0,next"},
		{"could you turn off my alarm", "cancel,alarm"},
		{"pause timer", "pause,timer"},
		{"resume timer", "resume,timer"},
		{"how much time is left on the timer", "status,timer"},
		{"what time is my alarm", "status,alarm"},
		{"snooze the alarm", "snooze"},
		{"play The Alarm", ""},
		{"what is a timer", ""},
		{"tell me how a timer works", ""},
	} {
		action, clarification := clockIntent(prepareVoice(test.input).Command)
		if action != test.action || clarification != "" {
			t.Errorf("%q: got %q, %q; want %q", test.input, action, clarification, test.action)
		}
	}
	if action, clarification := clockIntent("alarm at seven"); action != "" || clarification == "" {
		t.Errorf("ambiguous alarm: got %q, %q", action, clarification)
	}
}
