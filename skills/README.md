# Agent Skills

`SKILL.md` folders that teach an AI agent to use vber.ai well and safely. An agent that supports
Agent Skills reads each skill's `name` and `description` up front and loads the rest only when a
task needs it.

| Skill | Load it when the agent … |
|---|---|
| [`vber-mcp`](vber-mcp/SKILL.md) | has the vber.ai MCP server connected (tools such as `estimate_cost`, `create_video_task`) |
| [`vber-api`](vber-api/SKILL.md) | writes or runs code against `https://api.vber.ai/v1` |
| [`vber-cli`](vber-cli/SKILL.md) | runs the `vber` command in a terminal or a script |

**Install.** Copy the folders into your agent's skills directory — for Claude Code
`~/.claude/skills/` (every project) or `.claude/skills/` (one project). Other agents: see their
documentation for where skills live.

Every skill makes the same money habits non-negotiable: quote before paying, say the amount, send
the agreed estimate as `max_cost_estimate` on each paid call, stop at an approval, never split a request to stay under a limit,
retry only with the same idempotency key, and leave account changes to the human. The MCP server
and the approval flow: https://www.vber.ai/developers/agents.
