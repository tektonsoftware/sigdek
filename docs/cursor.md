[Back to the README](../README.md)

# Cursor

Cursor was renamed Grok Build on 30 November 2026. In these docs, "Cursor" means the Grok Build desktop app; its hook files keep their `.cursor` names.

**Grok Build's terminal app (`grok`) isn't supported yet.** It reads the same hook files but names tools and fields differently, so sessions there may be missed, recorded in part or recorded as Claude Code, and Block rules may not stop what they should.

## Recording Cursor

Cursor is recorded through SigDek's Cursor hooks: those `sigdek init` writes in a repository's `.cursor/hooks.json`, or those of SigDek's Cursor plugin. To set up a project, follow the [setup guide](setup.md).

Cursor reads `.cursor/hooks.json` from the workspace root, so open the project's top folder in Cursor, not a folder inside it.

## Cursor also runs Claude Code's hooks

Cursor also runs Claude Code's hooks by default: its Third-Party Imports setting loads `.claude/settings.json`, `.claude/settings.local.json` and `~/.claude/settings.json`. So in a repository set up with `sigdek init`, each Cursor action reaches SigDek's Claude Code hook as well as its Cursor hook.

SigDek's Claude Code hook stands aside when Cursor runs it. Each action in the desktop app is recorded once, by SigDek's Cursor hooks (from `sigdek init` or the Cursor plugin), and not as Claude Code.

## The Cursor plugin

SigDek's Cursor plugin isn't listed on the Cursor Marketplace yet (Cursor reviews each plugin by hand). Until it is, set up each repository with `sigdek init`, or, on Cursor's Teams and Enterprise plans, add it to a team marketplace with **Import from Repo** and `https://github.com/tektonsoftware/sigdek`, which lists the plugin in `.cursor-plugin/marketplace.json`.

The plugin's hooks use the sh-only commands, so the plugin records nothing in Cursor on Windows (it blocks nothing either). [Its README](../plugins/cursor/README.md) says what it runs, downloads, writes and sends.

## MCP tools

Cursor's general `preToolUse` and `postToolUse` hooks, which SigDek uses, don't name the MCP server, so for Cursor an MCP pattern like `github/merge_*` matches on the tool part. See [Rules](rules.md#mcp-tools-in-cursor).

## Cursor on Windows

See [Windows](windows.md). In short: set up the project with `sigdek init --windows`, or run `sigdek init` on Windows. Those hooks haven't been tried in the Cursor app on Windows yet.
