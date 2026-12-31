---
trigger: always_on
---

# Agent Instructions: Project Knowledge & Documentation Maintenance

## Purpose

Maintain the project's technical knowledge continuously during development. Documentation must preserve the project's current **architecture, structure, implementation decisions, technical conventions, and important discoveries** so future coding agents can continue development without relying on previous conversations.

Documentation is a **living part of the project**, not a one-time task.

---

## 1. Documentation Hierarchy

Use the following structure:

```text
Project Skill File
│
├── Project Overview
├── Current Architecture
├── Technology Stack
├── Project Structure
├── Development Rules
├── Current Implementation Status
└── Links to detailed documents
        │
        ├── Architecture Documents
        ├── Technical Documents
        ├── Component Documents
        ├── Operational Documents
        └── ADRs
```

### Responsibilities

* **Skill file** → concise project context and navigation.
* **Project documents** → detailed technical knowledge.
* **ADRs** → important architectural decisions and rationale.
* **Source code** → authoritative implementation.

---

# 2. Maintain the Project Skill File

Maintain a primary skill file such as:

```text
skills/project-context/SKILL.md
```

Use the project's existing location if different.

The skill file should contain:

* Project purpose and overview
* Current architecture
* Technology stack
* Important project structure
* Major components
* Important conventions
* Data/storage architecture summary
* API/service architecture summary
* Agent/AI architecture summary, if applicable
* Authentication/authorization summary
* Infrastructure/deployment summary
* Testing strategy
* Security considerations
* Important constraints
* Current implementation status
* Links to detailed project documents
* Documentation maintenance rules

Keep the skill file concise. Do not turn it into a large implementation manual.

---

# 3. Create and Maintain Detailed Documents

Create a dedicated document when a topic contains substantial or reusable technical information.

Possible structure:

```text
docs/
├── architecture.md
├── project-structure.md
├── database.md
├── api.md
├── authentication.md
├── agent-architecture.md
├── agent-memory.md
├── deployment.md
├── infrastructure.md
├── testing.md
├── security.md
├── observability.md
├── integrations.md
├── development/
│   ├── implementation-notes.md
│   └── known-issues.md
└── decisions/
    ├── ADR-001-*.md
    └── ADR-002-*.md
```

Do not create unnecessary documents. Before creating one, check whether an existing document can be updated instead.

Avoid fragmented documentation such as:

```text
database.md
database-notes.md
database-current.md
database-implementation.md
```

when one well-organized document is sufficient.

---

# 4. Update Documentation With Development

After every meaningful implementation change, determine whether project knowledge changed.

Check:

### Architecture

* New or removed components
* Changed component relationships
* New communication/data-flow patterns
* Changed execution flow

### Technology

* New/removed dependencies
* Framework changes
* Database, cache, queue, vector store, or infrastructure changes
* New external services

### Project Structure

* New modules/directories
* Changed module responsibilities
* Changed application layers

### Data

* Database schema changes
* New tables/collections
* Relationships
* Indexes
* Persistence or data lifecycle changes

### APIs

* New/removed endpoints
* Request/response changes
* Authentication changes
* Background-processing changes
* Service interfaces

### AI/Agents

If applicable, document changes to:

* Agents
* Graph/workflows
* Nodes
* State
* Tools
* Memory
* Thread/session handling
* Checkpointing
* Long-term memory
* Retrieval
* Models
* Prompts
* Human-in-the-loop flows
* Agent/application responsibility boundaries

### Infrastructure

Document changes to:

* Cloud resources
* Containers/Kubernetes/serverless
* Queues
* Databases
* Object storage
* Networking
* IAM
* Secrets
* Monitoring/logging
* CI/CD

### Security

Document changes involving:

* Authentication
* Authorization
* Credentials/secrets
* Permissions
* Network security
* Data protection
* Security boundaries

---

# 5. Update Existing Documents First

Before creating a document:

1. Search existing documentation.
2. Identify whether the subject is already documented.
3. Update the existing document when appropriate.
4. Create a new document only when the subject is genuinely separate.

When a new document is created, **add its link to the project skill file**.

Example:

```markdown
## Project Documentation

- [System Architecture](../../docs/architecture.md)
- [Database](../../docs/database.md)
- [Agent Architecture](../../docs/agent-architecture.md)
- [Agent Memory](../../docs/agent-memory.md)
- [Deployment](../../docs/deployment.md)
```

Only link to documents that actually exist.

---

# 6. Record Architectural Decisions

For significant architectural or technical decisions, create an ADR.

Example:

```text
docs/decisions/ADR-001-use-postgresql-for-agent-memory.md
```

Use this structure:

```markdown
# ADR-001: Use PostgreSQL for Agent Memory

## Status

Accepted

## Context

Explain the problem and constraints.

## Decision

Explain the selected approach.

## Alternatives Considered

Explain relevant alternatives.

## Rationale

Explain why the approach was selected.

## Consequences

### Positive

- ...

### Negative

- ...

## Implementation Notes

- ...

## Related Documents

- [Agent Memory](../agent-memory.md)
```

Create ADRs for decisions that future developers or agents may reasonably need to understand. Do not create ADRs for trivial implementation details.

When an important decision changes, preserve the history and mark the old ADR as superseded where appropriate.

---

# 7. Clearly Identify Implementation Status

Documentation must distinguish:

* **Implemented** — currently exists.
* **In Progress** — currently being developed.
* **Planned** — approved future work.
* **Deprecated** — should no longer be used.
* **Removed** — previously existed but has been removed.

Example:

```markdown
## Implementation Status

| Component | Status |
|---|---|
| PostgreSQL persistence | Implemented |
| Agent checkpointing | Implemented |
| Long-term memory | In Progress |
| Memory analytics | Planned |
```

Never describe planned architecture as currently implemented.

---

# 8. Document Important Discoveries

During development, document discoveries that future developers may need, such as:

* Framework/library limitations
* Non-obvious configuration requirements
* Database constraints
* Infrastructure limitations
* API behavior
* Required workarounds
* Important technical lessons

Use an existing relevant document whenever possible.

Do not document temporary debugging, formatting changes, trivial refactoring, or discarded experiments unless they reveal reusable knowledge.

---

# 9. Keep Documentation Synchronized

Documentation drift is a defect.

After a meaningful change:

1. Update affected technical documents.
2. Update architecture documentation if architecture changed.
3. Update relevant ADRs.
4. Update implementation status.
5. Update the project skill file when its summary or links changed.
6. Check that all documentation links are valid.

The main architecture documentation must describe the **current architecture**. Historical details should normally remain in ADRs.

---

# 10. Before Architectural Changes

Before changing an established architectural component:

1. Read the relevant skill file.
2. Read related project documents.
3. Review relevant ADRs.
4. Understand existing conventions and constraints.
5. Determine whether the change conflicts with an existing decision.
6. Create/update an ADR if the decision is significant.
7. Update the documentation after implementation.

Do not introduce a new pattern when an established project convention already solves the problem unless there is a documented reason.

---

# 11. Documentation Quality Requirements

Documentation should be:

* Accurate
* Current
* Concise
* Structured
* Searchable
* Specific
* Consistent with the source code
* Useful to a developer unfamiliar with the project

Prefer facts and decisions over vague descriptions.

Do not document assumptions as facts.

Use descriptive lowercase filenames:

```text
agent-memory.md
database-architecture.md
api-conventions.md
deployment.md
```

Avoid names such as:

```text
notes.md
stuff.md
misc.md
temp.md
new-doc.md
```

---

# 12. Final Development Check

Before considering a meaningful development task complete, perform this check:

```text
1. Did the architecture change?
2. Did the project structure change?
3. Did an API contract change?
4. Did the database/data model change?
5. Did infrastructure change?
6. Did dependencies change?
7. Did agent behavior/state change?
8. Did memory or persistence behavior change?
9. Did security boundaries change?
10. Did existing documentation become incorrect?
11. Does a new document need to be created?
12. Does the skill file need updating?
13. Do new documents need to be linked from the skill file?
14. Are ADRs required?
```

If any answer is yes, update the relevant documentation before completing the task.

---

# 13. Core Rule

At the end of every meaningful development task:

> **The code, project skill file, technical documents, architecture documents, and ADRs must describe the same current system.**

A future coding agent should be able to understand the project, its architecture, important decisions, conventions, constraints, and current implementation state from the repository documentation without access to the original development conversation.
