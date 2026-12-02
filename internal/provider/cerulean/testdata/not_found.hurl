GET https://ceruleanjobs.com/api/jobs/unknown-openings-mcp-job
User-Agent: amikai/openings-mcp (+https://github.com/amikai/openings-mcp)

HTTP 404
[Asserts]
jsonpath "$.error.code" == "not_found"
