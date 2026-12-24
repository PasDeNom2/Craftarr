package servers

import "testing"

func TestParsePlayerLine(t *testing.T) {
	const v, p, f = "[12:00:01] [Server thread/INFO]: ", "[12:00:01 INFO]: ", "[24Dec2026 12:00:01.123] [Server thread/INFO] [net.minecraft.server.MinecraftServer/]: "
	for _, c := range []struct {
		line string
		want PlayerLine
	}{
		{v + "Steve[/10.0.0.2:51234] logged in with entity id 12 at (1.5, 64.0, -3.2)", PlayerLine{Kind: "login", Name: "Steve", Text: "10.0.0.2", Extra: "1.5, 64.0, -3.2"}},
		{p + "Steve[/[0:0:0:0:0:0:0:1]:51234] logged in with entity id 12 at ([world]1.5, 64.0, -3.2)", PlayerLine{Kind: "login", Name: "Steve", Text: "0:0:0:0:0:0:0:1", Extra: "[world]1.5, 64.0, -3.2"}},
		{v + ".Bed_rock joined the game", PlayerLine{Kind: "join", Name: ".Bed_rock"}},
		{v + "Steve lost connection: Timed out", PlayerLine{Kind: "lost", Name: "Steve", Text: "Timed out"}},
		{v + "Steve (/10.0.0.2:51234) lost connection: Disconnected", PlayerLine{Kind: "lost", Name: "Steve", Text: "Disconnected"}},
		{f + "Steve left the game", PlayerLine{Kind: "leave", Name: "Steve"}},
		{f + "[Not Secure] <Steve> Alex died", PlayerLine{Kind: "chat", Name: "Steve", Text: "Alex died"}},
		{p + "<[VIP] Steve> salut", PlayerLine{Kind: "chat", Name: "[VIP] Steve", Text: "salut"}},
		{v + "* Steve danse", PlayerLine{Kind: "me", Name: "Steve", Text: "danse"}},
		{p + "Steve issued server command: /gamemode creative", PlayerLine{Kind: "command", Name: "Steve", Text: "/gamemode creative"}},
		{p + "Steve issued server command: /login azerty", PlayerLine{Kind: "command", Name: "Steve", Text: "/login •••"}},
		{v + "[Steve: Set own game mode to Creative Mode]", PlayerLine{Kind: "result", Name: "Steve", Text: "Set own game mode to Creative Mode"}},
		{v + "Steve has completed the challenge [Return to Sender]", PlayerLine{Kind: "advancement", Name: "Steve", Text: "Return to Sender", Extra: "challenge"}},
		{v + "Steve was slain by Alex using [Durandal]", PlayerLine{Kind: "death", Name: "Steve", Text: "was slain by Alex using [Durandal]", Extra: "Alex", With: "Durandal"}},
		{v + "Steve fell from a high place", PlayerLine{Kind: "death", Name: "Steve", Text: "fell from a high place"}},
		{v + "Steve walked into a cactus while trying to escape Alex", PlayerLine{Kind: "death", Name: "Steve", Text: "walked into a cactus while trying to escape Alex", Extra: "Alex"}},
		{v + "Starting minecraft server version 1.21.1", PlayerLine{Kind: "boot"}},
	} {
		got := parsePlayerLine(c.line)
		if got == nil || *got != c.want {
			t.Errorf("%s\n  lu : %+v", c.line, got)
		}
	}
	for _, l := range []string{"Steve died", v + "Steve was kicked by an operator", v + "Done (3.2s)!", v + "Steve moved too quickly! 1,2,3"} {
		if got := parsePlayerLine(l); got != nil {
			t.Errorf("%s ne doit pas compter : %+v", l, got)
		}
	}
}
