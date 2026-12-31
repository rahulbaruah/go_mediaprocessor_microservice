# Working on the product media processor

- Start with the [project context skill](.agents/skills/project-context/SKILL.md), [README](README.md) and [starter plan](docs/plans/starter-plan.md). Follow the [coding guidelines](.agents/rules/coding-instructions.md) and [knowledge maintenance rules](.agents/rules/agent-project-knowledge-documentation-maintenance-instructions.md).
- Keep Lambda startup in `cmd/processor`, contract and orchestration in `internal/processor`, native media work in `internal/media`, and S3 mechanics in `internal/storage`.
- Preserve the v1 JSON boundary, the three operation profiles and immutable output keys. No PHP, database, HTTP server or runtime user-supplied native tool flags belong here.
- Run `go test ./...` and `go vet ./...`. Use the Docker `verify` target for native media changes; it uses the release runtime's actual FFmpeg and libvips packages.
- Keep contract fixtures and the project context skill current. Distinguish locally verified behavior from tests that require access to staging AWS resources.
