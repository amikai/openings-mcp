# Each run follows a listing from the current index.
GET https://ceruleanjobs.com/api/search
User-Agent: amikai/openings-mcp (+https://github.com/amikai/openings-mcp)
[QueryStringParams]
limit: 1

HTTP 200
[Captures]
slug: jsonpath "$.results[0].slug"
url: jsonpath "$.results[0].url"
[Asserts]
jsonpath "$.total" isInteger
jsonpath "$.results[0].url" startsWith "https://ceruleanjobs.com/jobs/"

GET https://ceruleanjobs.com/api/jobs/{{slug}}
User-Agent: amikai/openings-mcp (+https://github.com/amikai/openings-mcp)

HTTP 200
[Asserts]
jsonpath "$.job.url" == "{{url}}"
jsonpath "$.job.slug" == "{{slug}}"
jsonpath "$.status" isString
jsonpath "$.canApply" isBoolean
