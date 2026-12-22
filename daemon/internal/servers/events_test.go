package servers

import "testing"

func TestJoinedPlayer(t *testing.T) {
	cases := map[string]string{
		"[12:34:56] [Server thread/INFO]: Steve joined the game":                       "Steve",
		"[12:34:56 INFO]: .Bedrock_Player joined the game":                             ".Bedrock_Player",
		"[12:34:56] [Server thread/INFO] [minecraft/PlayerList]: Alex joined the game": "Alex",
		"\x1b[33m[12:34:56 INFO]: Alex joined the game\x1b[0m":                         "Alex",
		"[12:34:56 INFO]: <Steve> Alex joined the game":                                "",
		"[12:34:56 INFO]: <Steve> x]: Alex joined the game":                            "",
		"[12:34:56 INFO]: Steve left the game":                                         "",
		"[BlockHost] Server stopped.":                                                  "",
	}
	for line, want := range cases {
		if got := joinedPlayer(line); got != want {
			t.Errorf("joinedPlayer(%q) = %q, want %q", line, got, want)
		}
	}
}
