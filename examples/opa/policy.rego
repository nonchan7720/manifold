package mcp.authz

import rego.v1

# data.policies[<group id>].tools is a list of "<server>/<tool>" glob patterns
# (see data.json). A group with no matching pattern grants nothing.
#
# Prompts are decided by the same two rules: prompts/get queries allow with
# the prompt name as input.tool, and prompts/list queries allowed_tools with
# each prompt as an element of input.tools. Prompt names are passed with a
# "prompt:" prefix, so "<server>/prompt:<prompt>" patterns grant prompts.
#
# Resources of MCP backends are decided the same way: resources/read queries
# allow with the URI as input.tool, and resources/list (and
# resources/templates/list) query allowed_tools with each URI (URI template).
# Names are passed with a "resource:" prefix. A URI contains "/", which "*"
# does not cross with the "/" delimiter below, so use "**":
# "<server>/resource:ui://**" grants the MCP Apps UI of a server,
# "<server>/resource:**" every resource.
# A "<server>/*" pattern still grants URIs without a "/" (e.g. "memo:today").

# input (tools/call, decisionPath.call):
#   {"user": "...", "groups": [...], "server": "...", "tool": "..."}
default allow := false

allow if {
	some group in input.groups
	some pattern in data.policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [input.server, input.tool]))
}

# input (tools/list, decisionPath.list):
#   {"user": "...", "groups": [...], "tools": [{"server": "...", "name": "..."}, ...]}
allowed_tools contains t if {
	some t in input.tools
	some group in input.groups
	some pattern in data.policies[group].tools
	glob.match(pattern, ["/"], sprintf("%s/%s", [t.server, t.name]))
}

# data.policies[<group id>].catalog is a plain boolean, independent of the
# tools glob patterns above.

# input (GET /mcp/list?tools=true, decisionPath.catalog):
#   {"user": "...", "groups": [...]}
default allow_catalog := false

allow_catalog if {
	some group in input.groups
	data.policies[group].catalog == true
}
