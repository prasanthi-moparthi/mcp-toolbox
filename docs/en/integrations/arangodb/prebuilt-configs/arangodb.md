---
title: "ArangoDB"
type: docs
description: "Details of the ArangoDB prebuilt configuration."
---

## ArangoDB

*   `--prebuilt` value: `arangodb`
*   **Environment Variables:**
    *   `ARANGODB_HOST`: ArangoDB server hostname or IP address (default: `127.0.0.1`).
    *   `ARANGODB_PORT`: Plain HTTP port (default: `8529`).
    *   `ARANGODB_DATABASE`: Name of an existing ArangoDB database.
    *   `ARANGODB_USER`: ArangoDB username.
    *   `ARANGODB_PASSWORD`: ArangoDB password.
    *   `ARANGODB_AUTH_METHOD`: `basic` or `jwt` (default: `basic`).
*   **Permissions:**
    *   The configured user must be allowed to run the AQL executed through the tool.
    *   Use a dedicated, least-privileged user (never `root`), with read-only access to the database unless the agent must modify data.
*   **Tools:**
    *   `execute_aql`: Executes a dynamic AQL query with optional bind variables.
