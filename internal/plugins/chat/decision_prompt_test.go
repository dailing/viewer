package chat

import (
	"strings"
	"testing"
)

func TestViewerPostPromptAppendedAfterEveryNonRawPrompt(t *testing.T) {
	role := SuperRole{ID: "role-a", Name: "utility", Prompt: "Handle miscellaneous work."}
	if strings.Contains(initialRolePrompt(role), "<viewer-decision>") || strings.Contains(initialRolePrompt(role), "viewer-file://") {
		t.Fatal("stable role prompt must not own per-turn Viewer protocols")
	}
	fresh := initialPrompt(Workspace{CommonPrompt: "Workspace rules"}, Chat{CommonPrompt: "Chat rules"}, role, "Earlier context", "fresh user request")
	bridge := "While you were away, missed work follows.\n\nCurrent routed message follows:\nbridged user request"
	for _, test := range []struct {
		name   string
		prompt string
	}{
		{name: "fresh", prompt: fresh},
		{name: "resumed", prompt: "resumed user request"},
		{name: "bridge", prompt: bridge},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := withViewerPostPrompt(test.prompt, false)
			if strings.Count(got, "Viewer local-file links:") != 1 || !strings.Contains(got, "[label](viewer-file:///absolute/path)") {
				t.Fatalf("file-link protocol must occur exactly once before the Decision protocol:\n%s", got)
			}
			if !strings.HasPrefix(got, test.prompt+"\n\n"+viewerFileLinkPostPrompt+"\n\n") {
				t.Fatalf("Viewer protocols must follow the complete routed prompt:\n%s", got)
			}
			if strings.Count(got, "<viewer-decision>") != 1 || !strings.HasSuffix(got, decisionPostPrompt) {
				t.Fatalf("Decision protocol must occur exactly once at the end:\n%s", got)
			}
			if !strings.Contains(decisionPostPrompt, "option_action: end_current_task") {
				t.Fatal("Decision protocol does not describe the Task-ending option")
			}
			if !strings.Contains(decisionPostPrompt, "compact task-specific abstract") || !strings.Contains(decisionPostPrompt, "Viewer creates a fallback Decision with the Task title") {
				t.Fatal("Decision protocol does not describe informative titles and the programmatic fallback")
			}
		})
	}
}

func TestViewerPostPromptLeavesRawUntouched(t *testing.T) {
	const prompt = "raw user request\n"
	if got := withViewerPostPrompt(prompt, true); got != prompt {
		t.Fatalf("raw prompt changed:\n%q", got)
	}
}
