# Prints the install directory of every Claude Code plugin that is installed and enabled for
# this project, one absolute path per line. Used by .claude/hooks/deny-outside-paths.sh.
#
# Inputs, each bound with --slurpfile (an empty array when the file is absent):
#   $installed  <config>/plugins/installed_plugins.json
#               {"plugins": {"name@market": [{scope, installPath, projectPath?}, …]}}
#   $user       <config>/settings.json
#   $project    <project>/.claude/settings.json
#   $local      <project>/.claude/settings.local.json
# and --arg proj, the project directory.
#
# enabledPlugins is merged in that order, so a later file overrides an earlier one — the same
# precedence Claude Code applies. A plugin counts only when its merged value is exactly true.
# An install entry counts when it is user-scoped, or when its projectPath is this project; a
# project- or local-scoped install for another repository does not.
#
# Example: with {"enabledPlugins":{"a@m":true}} in settings.json and an a@m entry at
# /x/a/1.0.0 in installed_plugins.json, this prints `/x/a/1.0.0`.

(($user[0].enabledPlugins // {})
  + ($project[0].enabledPlugins // {})
  + ($local[0].enabledPlugins // {})) as $enabled
| ($installed[0].plugins // {})
| to_entries[]
| select($enabled[.key] == true)
| .value[]
| select((.scope == "user" and .projectPath == null) or .projectPath == $proj)
| .installPath
| select(type == "string" and startswith("/"))
