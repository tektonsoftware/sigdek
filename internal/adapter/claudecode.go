package adapter

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tektonsoftware/sigdek/internal/event"
	"github.com/tektonsoftware/sigdek/internal/rules"
)

// ClaudeCodeEvents are the hook events SigDek registers in .claude/settings.json, and in its
// plugin's hooks/hooks.json. ClaudeCodeSkillEvent is registered apart from them.
var ClaudeCodeEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"PostToolUseFailure", "PermissionDenied", "SubagentStart", "SubagentStop", "Stop", "ConfigChange",
}

// ClaudeCodeSkillEvent fires before a shell command that a skill or slash command runs while it
// loads, for which Claude Code runs no PreToolUse hook. It is new in Claude Code 2.1.332, and an
// older version mustn't find it in the files that hold the other events: 2.1.331 opens a warning
// at every start when .claude/settings.json names it, and 2.1.200 loads none of a plugin's hook
// file that names it. So `sigdek init` and the plugin each keep it in a hook file of its own.
const ClaudeCodeSkillEvent = "PreSkillShellCommand"

// ClaudeCode handles one Claude Code hook event. Claude Code adds stdout to the model's
// context on some events, so Stdout is only ever set for a denial.
func ClaudeCode(raw []byte, ctx Context) Result {
	p, err := decodePayload(raw, !ctx.Partial)
	if err != nil {
		return Result{Drop: err.Error()}
	}
	if fromCursor(p) {
		// Before anything else, so no path records it: not a denial, not an attempted setup change.
		return Result{StandAside: true}
	}
	cwd := p.str("cwd")
	rec := func(evt string) *event.Record {
		r := newRecord(ctx, "claude-code", nil, p.str("session_id"), event.Str(p.str("prompt_id")), cwd, evt)
		r.PermissionMode = p.nullable("permission_mode")
		if id := p.str("agent_id"); id != "" {
			r.Subagent = &event.Subagent{ID: id, Type: p.str("agent_type")}
		}
		return r
	}
	toolInput := p["tool_input"]
	action := func(r *event.Record) []*event.Action {
		a, views, n := buildAction(claudeCodeAction(p.str("tool_name"), toolInput, cwd), toolInput, cwd)
		r.Action, r.Redactions = a, n
		return views
	}

	switch name := p.str("hook_event_name"); name {
	case "SessionStart":
		r := rec("session_start")
		r.Model = event.Optional(modelName(p.value("model")))
		return Result{Record: r}
	case "SessionEnd":
		return Result{Record: rec("session_end"), Flush: true}
	case "UserPromptSubmit":
		r := rec("prompt")
		r.Prompt = promptOf(p.str("prompt"))
		return Result{Record: r}
	case "PreToolUse":
		// Most of these write nothing: an allowed action is recorded by PostToolUse once it has
		// run, so the record (and its redaction) is built only for a denial or a setup change.
		f := claudeCodeAction(p.str("tool_name"), toolInput, cwd)
		views := actionViews(f, cwd)
		deny := ctx.Rules.MatchAny(views, rules.Deny)
		var setup *rules.Rule
		if deny == nil {
			// A change to SigDek's own setup may leave nothing to record it afterwards.
			if setup = ctx.Rules.MatchSetupAny(views); setup == nil {
				return Result{}
			}
		}
		r := rec("action")
		r.Action, r.Redactions = storedAction(f, views[0], toolInput)
		if deny == nil {
			return preRecord(r, setup)
		}
		return refuse(r, name, views[0], deny, toolInput)
	case ClaudeCodeSkillEvent:
		// The only event for this command: no hook runs once it is done. So an allowed one is
		// recorded here, as attempted and never as ran: it can still fail, and Claude Code may run
		// none of a skill's commands because its permission rules refuse one of them.
		r := rec("action")
		views := action(r)
		if deny := ctx.Rules.MatchAny(views, rules.Deny); deny != nil {
			return refuse(r, name, views[0], deny, toolInput)
		}
		if setup := ctx.Rules.MatchSetupAny(views); setup != nil {
			return preRecord(r, setup)
		}
		r.Outcome = "attempted"
		applyRule(r, views, ctx.Rules)
		return Result{Record: r}
	case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
		r := rec("action")
		views := action(r)
		switch name {
		case "PostToolUse":
			r.Outcome = "ran"
		case "PostToolUseFailure":
			r.Outcome = "failed"
		default:
			r.Outcome = "denied" // auto mode refused the call
		}
		// A setup change was also recorded as attempted at PreToolUse; this is its result.
		r.DurationMS = durationMS(p.num("duration_ms"))
		applyRule(r, views, ctx.Rules)
		return Result{Record: r}
	case "SubagentStart", "SubagentStop":
		evt := "subagent_start"
		if name == "SubagentStop" {
			evt = "subagent_stop"
		}
		r := rec(evt)
		if r.Subagent == nil {
			r.Subagent = &event.Subagent{Type: p.str("agent_type")}
		}
		return Result{Record: r}
	case "ConfigChange":
		r := rec("config_change")
		path, _, n := buildAction(actionFields{Kind: "other", Path: p.str("file_path")}, nil, cwd)
		r.Config = &event.Config{Source: event.Str(p.str("source")), Path: event.Str(path.Path)}
		r.Redactions = n
		return Result{Record: r}
	case "Stop":
		// Nothing to record. The turn is over, so its records go up now: an agent can sit idle
		// for hours after a turn, and no later hook would send them until the next prompt or
		// the session's end (SMOKE-1). One upload per turn is well under ingest's limit.
		return Result{Flush: true}
	case "":
		return Result{Drop: "hook input has no hook_event_name"}
	default:
		return Result{Drop: fmt.Sprintf("Claude Code event %q is not one SigDek records", name)}
	}
}

// refuse stops a command or tool call that a Block rule matched, in answer to the hook event evt.
func refuse(r *event.Record, evt string, view *event.Action, deny *rules.Rule, toolInput json.RawMessage) Result {
	blocked(r, view, deny, toolInput)
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            evt,
		"permissionDecision":       "deny",
		"permissionDecisionReason": denyMessage(deny),
	}})
	return Result{Record: r, Stdout: append(out, '\n')}
}

// fromCursor reports whether input sent to SigDek's Claude Code hook came from Cursor, which
// runs Claude Code's hooks as well as its own: its Third-Party Imports setting, on by default,
// loads hooks from .claude/settings.local.json, .claude/settings.json and
// ~/.claude/settings.json, so in a repository set up with `sigdek init` every Cursor action
// reaches both of SigDek's hooks. The Cursor hook records it; this one stands aside, so it is
// recorded once and as Cursor. Every Cursor hook input carries cursor_version,
// conversation_id and generation_id, and Claude Code's carries none of them, so the test is
// a top-level cursor_version field, or conversation_id and generation_id together. It reads
// only the input, never the environment: Claude Code run in Cursor's terminal inherits
// CURSOR_VERSION and CURSOR_PROJECT_DIR, and must still be recorded.
func fromCursor(p hookInput) bool {
	if _, ok := p["cursor_version"]; ok {
		return true
	}
	_, conversation := p["conversation_id"]
	_, generation := p["generation_id"]
	return conversation && generation
}

func claudeCodeAction(name string, rawInput json.RawMessage, cwd string) actionFields {
	in := decodeObject(rawInput)
	f := actionFields{Kind: "other", Name: name}
	switch name {
	case "Bash":
		f.Kind, f.Command = "shell", str(in, "command")
	case "PowerShell":
		// PowerShell runs its command in PowerShell. Rules and the record treat it as a shell
		// command (BB-RULE-1).
		shellCommand(&f, in)
	case "Monitor":
		// Monitor runs its command in the shell and watches the output, as a shell command
		// (BB-RULE-1). Without a command it watches a WebSocket, named by "ws": that is a web
		// action with that URL, so URL rules see it and the record shows where it connected.
		// Claude Code sends ws as {"url": ..., "protocols": [...]} (QA3-REC-1); a plain URL
		// string is read too.
		if c, _ := in["command"].(string); c == "" {
			if u := webSocketURL(in["ws"]); u != "" {
				f.Kind, f.URL = "web", u
				break
			}
		}
		shellCommand(&f, in)
	case "Read", "NotebookRead":
		f.Kind, f.Path = "file_read", str(in, "file_path", "notebook_path")
	case "Grep":
		searchFields(&f, str(in, "path"), str(in, "glob"), cwd)
	case "Glob":
		searchFields(&f, str(in, "path"), str(in, "pattern"), cwd)
	case "LS":
		f.Kind, f.Path = "file_read", str(in, "path")
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		f.Kind, f.Path = "file_edit", str(in, "file_path", "notebook_path")
	case "WebFetch":
		f.Kind, f.URL = "web", str(in, "url")
	case "WebSearch":
		f.Kind = "web"
	default:
		if server, tool, ok := splitMCP(name); ok {
			f.Kind, f.MCP = "mcp", &event.MCP{Server: server, Tool: tool}
		} else {
			shellCommand(&f, in)
		}
	}
	return f
}

// shellCommand makes a tool call a shell action when its input has a string "command": a tool
// that takes a command runs it, as far as rules can tell, so a Block rule on a command stops
// it whichever tool the agent picks, and the record keeps the command. It covers tools a newer
// agent version adds before SigDek knows their names; MCP tools are never passed here.
func shellCommand(f *actionFields, in map[string]any) {
	if c, ok := in["command"].(string); ok {
		f.Kind, f.Command = "shell", c
	}
}

// webSocketURL reads the address from Monitor's ws input: an object with a string "url", as
// Claude Code sends it, or the URL as a string.
func webSocketURL(ws any) string {
	switch v := ws.(type) {
	case string:
		return v
	case map[string]any:
		return str(v, "url")
	}
	return ""
}

// splitMCP parses "mcp__<server>__<tool>".
func splitMCP(name string) (string, string, bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", "", false
	}
	server, tool, ok := strings.Cut(rest, "__")
	return server, tool, ok && server != "" && tool != ""
}
