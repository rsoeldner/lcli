package cli

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rsoeldner/lcli/internal/linear"
)

// stateTypeOrder is the order in which Linear shows workflow state types.
var stateTypeOrder = []string{"triage", "backlog", "unstarted", "started", "completed", "canceled", "duplicate"}

// stateTypeRank sorts types lcli does not know after the known ones.
func stateTypeRank(typ string) int {
	if i := slices.Index(stateTypeOrder, typ); i >= 0 {
		return i
	}
	return len(stateTypeOrder)
}

func (a *App) issueStateCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "state <ID|URL> [STATE]",
		Short: "Show the team's workflow states, or move the issue to one of them",
		Long: `Without STATE, list the workflow states of the issue's team in workflow
order and mark the issue's current one. With STATE, move the issue to that
state; the name is matched case-insensitively and must be one of the team's
states (they are configured per team in Linear under Settings > Teams >
Workflow).`,
		Example: `  lcli issue state ENG-123
  lcli issue state ENG-123 "In Review"`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, id, err := a.open(cmd, args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			resp, err := linear.IssueWorkflow(ctx, s.client, id.String())
			if err != nil {
				return apiErr(s.account.Name, err)
			}
			issue := resp.Issue
			states := issue.Team.States.Nodes
			sort.SliceStable(states, func(i, j int) bool {
				ti, tj := stateTypeRank(states[i].Type), stateTypeRank(states[j].Type)
				if ti != tj {
					return ti < tj
				}
				return states[i].Position < states[j].Position
			})
			out := cmd.OutOrStdout()
			if len(args) == 1 {
				if dryRun {
					return usageErr("--dry-run needs a STATE")
				}
				fmt.Fprintf(out, "# Workflow states of team %s (%s is in %q)\n\n", issue.Team.Key, issue.Identifier, issue.State.Name)
				for _, st := range states {
					marker := ""
					if st.Id == issue.State.Id {
						marker = " <- current"
					}
					fmt.Fprintf(out, "- %s (%s)%s\n", st.Name, st.Type, marker)
				}
				return nil
			}
			names := make([]string, 0, len(states))
			target := -1
			for i, st := range states {
				names = append(names, st.Name)
				if strings.EqualFold(st.Name, strings.TrimSpace(args[1])) {
					target = i
				}
			}
			if target < 0 {
				return usageErr("team %s has no workflow state %q; available: %s", issue.Team.Key, args[1], strings.Join(names, ", "))
			}
			st := states[target]
			switch {
			case st.Id == issue.State.Id:
				fmt.Fprintf(out, "%s is already in %q\n", issue.Identifier, st.Name)
				return nil
			case dryRun:
				fmt.Fprintf(out, "Dry run: would move %s (account %s) from %q to %q. Nothing was changed.\n", issue.Identifier, s.account.Name, issue.State.Name, st.Name)
				return nil
			}
			upd, err := linear.SetIssueState(ctx, s.client, issue.Id, st.Id)
			if err == nil && !upd.IssueUpdate.Success {
				err = fmt.Errorf("issueUpdate reported no success")
			}
			if err != nil {
				return apiErr(s.account.Name, err)
			}
			fmt.Fprintf(out, "Moved %s from %q to %q\nURL: %s\n", issue.Identifier, issue.State.Name, st.Name, issue.Url)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the state change without making it")
	return cmd
}

type labelRef struct {
	id, name string
	isGroup  bool
}

// availableLabels returns every label an issue of the team can carry, by name.
func availableLabels(ctx context.Context, s *session, teamID string) ([]labelRef, error) {
	var (
		labels []labelRef
		after  *string
	)
	for {
		resp, err := linear.AvailableLabels(ctx, s.client, teamID, after)
		if err != nil {
			return nil, apiErr(s.account.Name, err)
		}
		conn := resp.IssueLabels
		for _, l := range conn.Nodes {
			labels = append(labels, labelRef{id: l.Id, name: l.Name, isGroup: l.IsGroup})
		}
		if !conn.PageInfo.HasNextPage {
			break
		}
		cursor := conn.PageInfo.EndCursor
		if cursor == "" || (after != nil && *after == cursor) {
			return nil, apiErr(s.account.Name, fmt.Errorf("label pagination did not advance (cursor %q)", cursor))
		}
		after = &cursor
	}
	sort.SliceStable(labels, func(i, j int) bool { return strings.ToLower(labels[i].name) < strings.ToLower(labels[j].name) })
	return labels, nil
}

func findLabel(labels []labelRef, name string) (labelRef, bool) {
	for _, l := range labels {
		if strings.EqualFold(l.name, strings.TrimSpace(name)) {
			return l, true
		}
	}
	return labelRef{}, false
}

func labelNames(labels []labelRef) string {
	names := make([]string, 0, len(labels))
	for _, l := range labels {
		if !l.isGroup {
			names = append(names, l.name)
		}
	}
	return orNone(strings.Join(names, ", "))
}

func (a *App) issueLabelCmd() *cobra.Command {
	var (
		add, remove []string
		dryRun      bool
	)
	cmd := &cobra.Command{
		Use:   "label <ID|URL> [--add NAME]... [--remove NAME]...",
		Short: "Show the issue's and the available labels, or add/remove labels (e.g. Bug)",
		Long: `Without flags, list the issue's labels and the labels available to it (its
team's and the workspace's). --add and --remove change the issue's labels;
names are matched case-insensitively and must already exist in Linear. All
names are checked before anything is changed.`,
		Example: `  lcli issue label ENG-123
  lcli issue label ENG-123 --add Bug
  lcli issue label ENG-123 --add Bug --remove Feature`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, n := range add {
				for _, r := range remove {
					if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(r)) {
						return usageErr("label %q is given to both --add and --remove", n)
					}
				}
			}
			if dryRun && len(add)+len(remove) == 0 {
				return usageErr("--dry-run needs --add or --remove")
			}
			s, id, err := a.open(cmd, args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			resp, err := linear.IssueLabels(ctx, s.client, id.String())
			if err != nil {
				return apiErr(s.account.Name, err)
			}
			issue := resp.Issue
			current := make([]labelRef, 0, len(issue.Labels.Nodes))
			for _, l := range issue.Labels.Nodes {
				current = append(current, labelRef{id: l.Id, name: l.Name})
			}
			out := cmd.OutOrStdout()

			var available []labelRef
			if len(add) > 0 || len(remove) == 0 {
				if available, err = availableLabels(ctx, s, issue.Team.Id); err != nil {
					return err
				}
			}
			if len(add)+len(remove) == 0 {
				fmt.Fprintf(out, "# Labels of %s\n\n- On the issue: %s\n- Available in team %s: %s\n",
					issue.Identifier, labelNames(current), issue.Team.Key, labelNames(available))
				return nil
			}

			type change struct {
				label  labelRef
				remove bool
			}
			var changes []change
			for _, n := range add {
				l, ok := findLabel(available, n)
				switch {
				case !ok:
					return usageErr("no label %q is available to team %s; available: %s", n, issue.Team.Key, labelNames(available))
				case l.isGroup:
					return usageErr("%q is a label group; add one of its labels instead", l.name)
				}
				if _, has := findLabel(current, n); has {
					fmt.Fprintf(out, "%s already has label %s\n", issue.Identifier, l.name)
					continue
				}
				changes = append(changes, change{label: l})
			}
			for _, n := range remove {
				l, has := findLabel(current, n)
				if !has {
					fmt.Fprintf(out, "%s does not have label %s\n", issue.Identifier, strings.TrimSpace(n))
					continue
				}
				changes = append(changes, change{label: l, remove: true})
			}

			for _, c := range changes {
				verb, done, prep := "add", "Added", "to"
				if c.remove {
					verb, done, prep = "remove", "Removed", "from"
				}
				if dryRun {
					fmt.Fprintf(out, "Dry run: would %s label %s %s %s (account %s). Nothing was changed.\n",
						verb, c.label.name, prep, issue.Identifier, s.account.Name)
					continue
				}
				if err := setLabel(ctx, s, issue.Id, c.label.id, c.remove); err != nil {
					return err
				}
				fmt.Fprintf(out, "%s label %s %s %s\n", done, c.label.name, prep, issue.Identifier)
			}
			if !dryRun {
				fmt.Fprintf(out, "URL: %s\n", issue.Url)
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&add, "add", nil, "add this label to the issue (repeatable)")
	cmd.Flags().StringArrayVar(&remove, "remove", nil, "remove this label from the issue (repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the label changes without making them")
	return cmd
}

func setLabel(ctx context.Context, s *session, issueID, labelID string, remove bool) error {
	var (
		ok  bool
		err error
	)
	if remove {
		var r *linear.RemoveIssueLabelResponse
		r, err = linear.RemoveIssueLabel(ctx, s.client, issueID, labelID)
		ok = err == nil && r.IssueRemoveLabel.Success
	} else {
		var r *linear.AddIssueLabelResponse
		r, err = linear.AddIssueLabel(ctx, s.client, issueID, labelID)
		ok = err == nil && r.IssueAddLabel.Success
	}
	if err == nil && !ok {
		err = fmt.Errorf("label change reported no success")
	}
	if err != nil {
		return apiErr(s.account.Name, err)
	}
	return nil
}
