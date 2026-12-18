package report

import (
	"strings"
	"testing"

	"github.com/Dmetrikx/necrolog/internal/learning"
)

func TestEditorialFallbackKeepsVoiceAndGroundedHighlights(t *testing.T) {
	previous := 2
	hours := 76.0
	facts := Facts{
		ZombieKills:    300,
		KillHighlights: []KillHighlight{{Player: "Bry", Kills: 198, LikelyRoadkills: 8}},
		SkillGains:     []SkillGain{{Player: "remeku", Skill: "Carpentry", Previous: &previous, Level: 3}},
		Learning:       []learning.Activity{{Player: "remeku", Pages: 68, Finished: 1}},
		Events:         []Event{{Kind: "player.died", Player: "Sam", Death: &Death{Hours: &hours}}},
	}
	for _, tc := range []struct {
		kind             Kind
		voice, highlight string
	}{
		{SessionRecap, "night desk", "At least 300 zombie kills"},
		{Journal, "camp notebook", "remeku read 68 pages and finished a book"},
		{Newspaper, "county desk", "Sam died with 76 hours survived"},
		{Weekly, "Sunday desk", "remeku took Carpentry from level 2 to 3"},
	} {
		body := facts.EditorialFallback(tc.kind)
		if !strings.Contains(body, tc.voice) || !strings.Contains(body, tc.highlight) ||
			!strings.Contains(body, "Bry accounted for 198, including 8 likely roadkills") {
			t.Errorf("%s fallback lost its voice or factual count: %s", tc.kind, body)
		}
	}

	sparse := (Facts{Connections: 1}).EditorialFallback(Newspaper)
	if !strings.Contains(sparse, "county desk") || strings.Contains(sparse, "zombie") {
		t.Fatalf("sparse facts should retain the voice without inventing details: %s", sparse)
	}
}
