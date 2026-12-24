---
title: "ArangoDB Source"
linkTitle: "Source"
type: docs
weight: 1
description: >
  Connect MCP Toolbox to an ArangoDB database over plain HTTP.
no_list: true
---

## About

The ArangoDB source connects to one ArangoDB database using username/password
authentication over plain HTTP. The default ArangoDB HTTP port is `8529`.

Two authentication methods are supported:

- `basic` (default): the username and password are sent as HTTP Basic
  authentication on every request.
- `jwt`: the username and password are exchanged once for a JSON Web Token via
  `POST /_open/auth`. The token is sent as a bearer token and a new one is
  requested automatically when ArangoDB rejects it (for example after it
  expires).

{{< notice warning >}}
This implementation supports plain HTTP only. TLS/SSL and connection strings
are intentionally not supported.
{{< /notice >}}

## Available Tools

{{< list-tools >}}

## Requirements

An ArangoDB server reachable over HTTP, a database that already exists, and a
user with access to that database.

{{< notice warning >}}
Tools on this source can run any AQL the configured user is allowed to run,
including writes. Use a dedicated, least-privileged ArangoDB user, never `root`.
Grant it access only to the database the source points at, and grant it
read-only access (`ro`) unless the agent must modify data.
{{< /notice >}}

## Example

```yaml
kind: source
name: my-arangodb
type: arangodb
host: 127.0.0.1
port: 8529
database: toolbox
user: toolbox
password: ${ARANGODB_PASSWORD}
```

To authenticate with a JWT obtained from the credentials instead:

```yaml
kind: source
name: my-arangodb
type: arangodb
host: 127.0.0.1
port: 8529
database: toolbox
user: toolbox
password: ${ARANGODB_PASSWORD}
authMethod: jwt
```

{{< notice tip >}}
Use `${ARANGODB_PASSWORD}` rather than storing the password in the YAML file.
{{< /notice >}}

## Reference

| **field** | **type** | **required** | **description** |
|---|:---:|:---:|---|
| type | string | true | Must be `arangodb`. |
| host | string | true | ArangoDB server hostname or IP address. |
| port | integer | true | Plain HTTP port, normally `8529`. |
| database | string | true | Existing ArangoDB database name. |
| user | string | true | ArangoDB username. |
| password | string | true | ArangoDB password; environment-variable substitution is supported. |
| authMethod | string | false | `basic` (default) sends HTTP Basic authentication on every request; `jwt` logs in via `/_open/auth` and sends the returned token. |
