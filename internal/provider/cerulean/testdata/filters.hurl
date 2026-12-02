GET https://ceruleanjobs.com/api/search
User-Agent: amikai/openings-mcp (+https://github.com/amikai/openings-mcp)
[QueryStringParams]
brand: audemars-piguet
country: USA
limit: 1

HTTP 200
[Asserts]
jsonpath "$.total" isInteger
jsonpath "$.limit" == 1
jsonpath "$.offset" == 0

GET https://ceruleanjobs.com/api/search
User-Agent: amikai/openings-mcp (+https://github.com/amikai/openings-mcp)
[QueryStringParams]
brand: unknown-openings-mcp-brand
limit: 1

HTTP 200
[Asserts]
jsonpath "$.total" == 0
jsonpath "$.warnings[0].code" == "unknown_value"
