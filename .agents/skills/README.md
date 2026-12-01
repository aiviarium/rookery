# Agent skills

Skills for coding agents that work with Rookery. Each skill is a folder with a
`SKILL.md` that starts with a YAML header (`name`, `description`) and then
has the instructions in Markdown.

| Skill | Use it to |
| --- | --- |
| [`install-rookery`](install-rookery/SKILL.md) | Install the rookery CLI or a Rookery server, enrol hosts and nests, make installer media, or put Ubuntu on a server from a rescue system |
| [`rookery-ui`](rookery-ui/SKILL.md) | Build the console's places and views on Sparrow's UI kit, and Rookery's mid-level parts such as the rich-text editor |
| `ui-sdk` | Use ui-sdk's behaviours and components. A link to the skill in `web/node_modules/@ui-sdk/core`, so it matches the installed version; it resolves after `bun install` in `web/` |

`.claude/skills` is a link to this folder, so Claude Code finds the same skills.
