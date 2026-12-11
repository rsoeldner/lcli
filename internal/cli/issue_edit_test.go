package cli

import (
	"testing"
)

// serveTriage installs ENG-123 in "In Progress" with label Frontend, a
// workflow returned out of order, and labels served in two pages.
func serveTriage(f *fakeLinear) {
	f.on("IssueWorkflow", func(vars map[string]any) gqlResult {
		state := func(id, name, typ string, pos float64) map[string]any {
			return map[string]any{"id": id, "name": name, "type": typ, "position": pos}
		}
		return gqlResult{Data: map[string]any{"issue": map[string]any{
			"id": "issue-uuid-1", "identifier": "ENG-123", "url": "https://linear.app/eng/issue/ENG-123",
			"state": map[string]any{"id": "s-progress", "name": "In Progress"},
			"team": map[string]any{"key": "ENG", "states": map[string]any{"nodes": []any{
				state("s-dup", "Duplicate", "duplicate", 0),
				state("s-done", "Done", "completed", 0),
				state("s-review", "In Review", "started", 2),
				state("s-backlog", "Backlog", "backlog", 0),
				state("s-progress", "In Progress", "started", 1),
			}}},
		}}}
	})
	f.on("IssueLabels", func(vars map[string]any) gqlResult {
		return gqlResult{Data: map[string]any{"issue": map[string]any{
			"id": "issue-uuid-1", "identifier": "ENG-123", "url": "https://linear.app/eng/issue/ENG-123",
			"team":   map[string]any{"id": "team-uuid", "key": "ENG"},
			"labels": map[string]any{"nodes": []any{map[string]any{"id": "l-frontend", "name": "Frontend"}}},
		}}}
	})
	f.on("AvailableLabels", func(vars map[string]any) gqlResult {
		label := func(id, name string, group bool) map[string]any {
			return map[string]any{"id": id, "name": name, "isGroup": group}
		}
		if vars["after"] == nil {
			return gqlResult{Data: map[string]any{"issueLabels": map[string]any{
				"nodes":    []any{label("l-frontend", "Frontend", false), label("l-type", "Type", true)},
				"pageInfo": map[string]any{"hasNextPage": true, "endCursor": "cursor-1"},
			}}}
		}
		return gqlResult{Data: map[string]any{"issueLabels": map[string]any{
			"nodes":    []any{label("l-bug", "Bug", false)},
			"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
		}}}
	})
	f.on("SetIssueState", func(vars map[string]any) gqlResult {
		return gqlResult{Data: map[string]any{"issueUpdate": map[string]any{"success": true}}}
	})
	f.on("AddIssueLabel", func(vars map[string]any) gqlResult {
		return gqlResult{Data: map[string]any{"issueAddLabel": map[string]any{"success": true}}}
	})
	f.on("RemoveIssueLabel", func(vars map[string]any) gqlResult {
		return gqlResult{Data: map[string]any{"issueRemoveLabel": map[string]any{"success": true}}}
	})
}

func TestIssueStateList(t *testing.T) {
	f := newFakeLinear(t)
	serveTriage(f)
	r := run(t, newTestApp(t, f), "issue", "state", "ENG-123")
	wantCode(t, r, ExitOK)
	wantContains(t, r.Stdout, "- Backlog (backlog)\n- In Progress (started) <- current\n- In Review (started)\n- Done (completed)\n- Duplicate (duplicate)\n")
}

func TestIssueStateMove(t *testing.T) {
	f := newFakeLinear(t)
	serveTriage(f)
	r := run(t, newTestApp(t, f), "issue", "state", "ENG-123", "in review")
	wantCode(t, r, ExitOK)
	wantContains(t, r.Stdout, `Moved ENG-123 from "In Progress" to "In Review"`, "URL: https://linear.app/eng/issue/ENG-123")
	calls := f.callsTo("SetIssueState")
	if len(calls) != 1 || calls[0].Vars["id"] != "issue-uuid-1" || calls[0].Vars["stateId"] != "s-review" {
		t.Fatalf("SetIssueState calls = %+v", calls)
	}
}

func TestIssueStateNoWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"unknown": {[]string{"Verified"}, ExitUsage, `no workflow state "Verified"; available: Backlog, In Progress, In Review, Done, Duplicate`},
		"current": {[]string{"In Progress"}, ExitOK, `ENG-123 is already in "In Progress"`},
		"dry run": {[]string{"Done", "--dry-run"}, ExitOK, `would move ENG-123 (account eng) from "In Progress" to "Done"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLinear(t)
			serveTriage(f)
			r := run(t, newTestApp(t, f), append([]string{"issue", "state", "ENG-123"}, tc.args...)...)
			wantCode(t, r, tc.code)
			wantContains(t, r.Stdout+r.Stderr, tc.want)
			if n := len(f.callsTo("SetIssueState")); n != 0 {
				t.Fatalf("SetIssueState called %d times", n)
			}
		})
	}
}

func TestIssueLabelList(t *testing.T) {
	f := newFakeLinear(t)
	serveTriage(f)
	r := run(t, newTestApp(t, f), "issue", "label", "ENG-123")
	wantCode(t, r, ExitOK)
	wantContains(t, r.Stdout, "- On the issue: Frontend\n- Available in team ENG: Bug, Frontend\n")
	if calls := f.callsTo("AvailableLabels"); len(calls) != 2 || calls[0].Vars["teamId"] != "team-uuid" || calls[1].Vars["after"] != "cursor-1" {
		t.Fatalf("AvailableLabels calls = %+v", calls)
	}
}

func TestIssueLabelAddAndRemove(t *testing.T) {
	f := newFakeLinear(t)
	serveTriage(f)
	r := run(t, newTestApp(t, f), "issue", "label", "ENG-123", "--add", "bug", "--add", "Frontend", "--remove", "frontend", "--remove", "Backend")
	wantCode(t, r, ExitUsage)
	wantContains(t, r.Stderr, `label "Frontend" is given to both --add and --remove`)

	r = run(t, newTestApp(t, f), "issue", "label", "ENG-123", "--add", "bug", "--add", "Frontend", "--remove", "Backend")
	wantCode(t, r, ExitOK)
	wantContains(t, r.Stdout, "ENG-123 already has label Frontend", "ENG-123 does not have label Backend", "Added label Bug to ENG-123", "URL: ")
	adds := f.callsTo("AddIssueLabel")
	if len(adds) != 1 || adds[0].Vars["id"] != "issue-uuid-1" || adds[0].Vars["labelId"] != "l-bug" {
		t.Fatalf("AddIssueLabel calls = %+v", adds)
	}

	r = run(t, newTestApp(t, f), "issue", "label", "ENG-123", "--remove", "frontend")
	wantCode(t, r, ExitOK)
	wantContains(t, r.Stdout, "Removed label Frontend from ENG-123")
	removes := f.callsTo("RemoveIssueLabel")
	if len(removes) != 1 || removes[0].Vars["labelId"] != "l-frontend" {
		t.Fatalf("RemoveIssueLabel calls = %+v", removes)
	}
}

func TestIssueLabelNoWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"unknown": {[]string{"--add", "Bug", "--add", "Nope"}, ExitUsage, `no label "Nope" is available to team ENG; available: Bug, Frontend`},
		"group":   {[]string{"--add", "Type"}, ExitUsage, `"Type" is a label group`},
		"dry run": {[]string{"--add", "Bug", "--remove", "Frontend", "--dry-run"}, ExitOK, "would remove label Frontend from ENG-123 (account eng)"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLinear(t)
			serveTriage(f)
			r := run(t, newTestApp(t, f), append([]string{"issue", "label", "ENG-123"}, tc.args...)...)
			wantCode(t, r, tc.code)
			wantContains(t, r.Stdout+r.Stderr, tc.want)
			if n := len(f.callsTo("AddIssueLabel")) + len(f.callsTo("RemoveIssueLabel")); n != 0 {
				t.Fatalf("label mutations called %d times", n)
			}
		})
	}
}
