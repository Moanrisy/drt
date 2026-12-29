package ui

import "testing"

func TestParseTarget(t *testing.T) {
	for in, want := range map[string]target{
		" 9177648978\n": {id: 9177648978},
		"https://www.dotabuff.com/matches/9177648978":     {id: 9177648978},
		"https://www.opendota.com/matches/917/laning?x=1": {id: 917},
		"opendota.com/matches/917/":                       {id: 917},
		"http://DOTABUFF.com/matches/917#a":               {id: 917},
		`"C:\Program Files\Steam\a b\917.dem"`:            {path: `C:\Program Files\Steam\a b\917.dem`},
		`'/home/me/x.dem.bz2'`:                            {path: "/home/me/x.dem.bz2"},
		"917.dem":                                         {path: "917.dem"},
		"file:///C:/a%20b/917.dem":                        {path: "C:/a b/917.dem"},
		`C:\replays\dotabuff.com\matches\1.dem`:           {path: `C:\replays\dotabuff.com\matches\1.dem`},
	} {
		if got, err := parseTarget(in); err != nil || got != want {
			t.Errorf("%q: got %+v, %v", in, got, err)
		}
	}
	for in, want := range map[string]error{
		"": errNoTarget, `""`: errNoTarget, "0": errBadID, "99999999999999999999999": errBadID,
		"hello": errNotTarget, "-5": errNotTarget,
		"https://www.dotabuff.com/players/1":        errBadLink,
		"https://evil.com/dotabuff.com/matches/123": errBadLink,
	} {
		if _, err := parseTarget(in); err != want {
			t.Errorf("%q: got %v, want %v", in, err, want)
		}
	}
}
