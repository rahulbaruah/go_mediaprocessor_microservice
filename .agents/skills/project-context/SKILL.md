---
name: project-context
description: Use when working on the product media processor to understand its Lambda architecture, S3 and media contracts, validation commands, and outstanding release gates.
---

# Project Context & Development Knowledge

## Purpose

This skill provides the coding agent with the project's persistent technical context.
The project documentation is a living knowledge base. As development continues, keep the skill file and linked project documents synchronized with the actual implementation.

## Project overview and architecture

One Go Lambda processes one Laravel product upload from private, versioned S3 into a complete v1 manifest. Laravel owns authorization, dispatch, publication, current-job checks and retention. There is no PHP code, database connection, HTTP server, webhook or S3 trigger here.

| Area | Responsibility |
| --- | --- |
| `cmd/processor` | Go Lambda Runtime API, startup config, shared AWS SDK v2 clients |
| `internal/processor` | Strict invocation validation, budgets, workflows, response and S3 key profiles |
| `internal/media` | FFmpeg/ffprobe MP4 and screenshots; libvips WebPs with header and output validation |
| `internal/storage` | Version-specific streaming reads and conditional writes verified by `HeadObject` |
| `contracts/v1` | Shareable request/response JSON Schemas and valid/invalid fixtures |
| `Dockerfile` | Debian amd64 Lambda runtime and native test target; no production emulator |

## Conventions and boundaries

- The three operations return exactly nine video/poster outputs or eight image/poster outputs. `xl` is a label for the only MP4. Poster-only never touches a video.
- Pass immutable S3 versions, not paths on the caller's disk, URLs or bytes. Derive keys server-side; never overwrite existing outputs. A retry re-encodes locally and accepts only matching remote metadata. Bump `ProfileVersion` if native output can change and drain in-flight jobs on the previous profile.
- Run native commands with bounded resources, fixed arguments, no shell and private generated scratch paths. Use the Lambda role, S3 bucket policy and optional SSE-KMS configuration rather than embedded credentials.
- Update this skill and the operational docs after meaningful behavior changes. Separate local checks from staging evidence.

## Implementation status

- Implemented: v1 schemas, typed Lambda handler, versioned S3 storage, all three media workflows, resource controls and pinned-base amd64 build.
- Verified locally: Go contract/workflow/storage tests, native FFmpeg/libvips fixtures, partial-upload replay through the AWS SDK against a loopback S3 stub, and emulator responses for invalid requests and insufficient `/tmp` space.
- Pending release gate: authenticated staging invocation, deployed latency/memory/disk benchmarking and admission tuning, alias rollback, and Laravel caller rollout. No staging deployment is implied by the local build.
- Release blocker (checked 2026-12-31): the host's AWS CLI authenticates as `arn:aws:iam::184549082225:user/rahul` (ap-south-1). That account holds unrelated workloads (`xerp-*`, `xcraft-*`, backups) and no media-processor ECR repo, bucket, role or function. IAM introspection (`ListAttachedUserPolicies`, `SimulatePrincipalPolicy`) is denied, so role-creation rights are unknown. Nothing was created; an owner must approve a dedicated staging account/prefix, execution role and cost before running the release gate.

## Documentation

- [README](../../../README.md): contract usage, local verification and AWS operations.
- [Agents](../../../Agents.md): development entry point and workspace conventions.
- [Starter plan](../../../docs/plans/starter-plan.md): requirements, acceptance criteria and Laravel handoff.
