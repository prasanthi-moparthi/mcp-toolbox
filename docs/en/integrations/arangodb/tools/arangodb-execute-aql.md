---
title: "arangodb-execute-aql"
type: docs
weight: 1
description: >
  Execute a dynamic AQL query against ArangoDB.
---

## About

`arangodb-execute-aql` accepts a complete AQL query at invocation time. It
supports read and write queries and sends `bindVars` to ArangoDB as native AQL
bind variables. Object and scalar rows are preserved in the `results` array.

{{< notice warning >}}
This tool permits arbitrary AQL, including writes and administrative operations
allowed by the configured ArangoDB user. Use a dedicated, least-privileged
account (never `root`), with read-only access unless writes are required.
{{< /notice >}}

## Compatible Sources

{{< compatible-sources >}}

## Parameters

| **parameter** | **type** | **required** | **description** |
|---|:---:|:---:|---|
| query | string | true | A complete AQL query to execute. |
| bindVars | object | false | AQL bind variables. Collection binds for `@@collection` use the `@collection` key. |

## Example

```yaml
kind: tool
name: execute-aql
type: arangodb-execute-aql
source: my-arangodb
description: Execute a dynamic AQL query against ArangoDB.
```

Invoke it with an MCP input payload such as:

```json
{
  "query": "FOR doc IN @@collection FILTER doc.status == @status LIMIT @limit RETURN doc",
  "bindVars": {
    "@collection": "customers",
    "status": "active",
    "limit": 10
  }
}
```

## Output Format

The tool returns a JSON-compatible object:

```json
{
  "results": [{"name": "toolbox"}, 1, null],
  "count": 3,
  "stats": {
    "scannedFull": 120,
    "scannedIndex": 0,
    "filtered": 117,
    "executionTime": 0.0021,
    "peakMemoryUsage": 32768
  }
}
```

For no returned rows, `results` is `[]` and `count` is `0`.

`stats` holds the execution statistics ArangoDB reports for the query, such as
documents scanned without an index (`scannedFull`) or with one
(`scannedIndex`), documents dropped by filters (`filtered`), writes
(`writesExecuted`, `writesIgnored`), and run time in seconds (`executionTime`).
Counters that are zero are omitted. A high `scannedFull` relative to `count`
suggests the query would benefit from an index.

## Reference

| **field** | **type** | **required** | **description** |
|---|:---:|:---:|---|
| type | string | true | Must be `arangodb-execute-aql`. |
| source | string | true | Name of an ArangoDB source. |
| description | string | true | Tool description shown to MCP clients. |

## Troubleshooting

Errors caused by the query itself are returned to the agent with ArangoDB's
error number and message, so it can correct the query and try again. Common
ones:

| **ArangoDB error** | **cause** |
|---|---|
| 1501 | AQL syntax error. |
| 1203 | The collection or view in the query does not exist. |
| 1551 | The query uses a bind variable missing from `bindVars`. |
| 1552 | `bindVars` contains a variable the query does not use. |
| 1210 | A write violated a unique constraint. |

The following are returned as server errors instead, since changing the query
does not fix them:

| **failure** | **what to check** |
|---|---|
| Authentication (HTTP 401) | The source's `user`, `password` and `authMethod`. |
| Permission (HTTP 403) | The user's access to the database and collections. |
| Rate limiting (HTTP 429) | Retry later, or reduce the request rate. |
| ArangoDB server error (HTTP 5xx) | The ArangoDB server logs. |
| ArangoDB unreachable (connection refused, DNS failure, timeout) | That ArangoDB is running and reachable at the source's `host` and `port`. |
