# Go product media processor on AWS Lambda

**Status: implementation plan for a new, standalone repository.** Copy this file into the new repository. Nothing in this plan requires the Laravel source tree at build or runtime.

## Goal and boundaries

Move the CPU-intensive product media work out of Laravel. Build one Go Lambda function, packaged as a Linux container with FFmpeg, ffprobe and libvips. Read private source objects from S3, write processed objects to S3, and return a small JSON manifest. No database access, HTTP server, webhooks, S3 event triggers, additional queues or second compute service.

The public upload request stays asynchronous for video: **a Laravel queue worker waits for Lambda, not the browser**. The worker uses the AWS SDK's `Invoke` API with `InvocationType: RequestResponse`. One invocation processes one upload, including all its sizes. Only the three product workflows below are exposed, not arbitrary FFmpeg arguments or a general image editing API.

| Operation | Input | Required output |
| --- | --- | --- |
| `product_video` | MP4, optionally a custom poster image | One compressed MP4 plus eight WebP posters |
| `product_image` | One product or variant image | Eight WebP images |
| `product_video_poster` | Replacement poster for an existing video | Eight WebP posters; do not read, replace or re-encode the video |

## 1. Define the integration contract

1. Laravel authorizes the upload, allocates a unique `jobId` per new upload/replacement, stores the source(s) under a private S3 staging prefix and records the current job against the media group. Dispatch only after the upload and database commit succeed. Never send local paths, file bytes, credentials or signed URLs.
2. The queued job invokes the configured Lambda alias. The function validates the event and reads the specified immutable S3 object versions. Use a versioned staging bucket; capture the `VersionId` from each upload.
3. Lambda processes locally under `/tmp`, verifies and uploads every required output, then returns the manifest. Laravel checks the invocation and manifest before publishing the new media. No callback is required.

**Example invocation** (JSON, no API Gateway envelope):

```json
{
  "schemaVersion": 1,
  "jobId": "d02aa1f3-069c-462a-b311-b620ad332f90",
  "operation": "product_video",
  "productId": 42,
  "source": {
    "key": "staging/products/42/d02aa1f3-069c-462a-b311-b620ad332f90/source.mp4",
    "versionId": "example-source-version"
  },
  "poster": {
    "key": "staging/products/42/d02aa1f3-069c-462a-b311-b620ad332f90/poster.jpg",
    "versionId": "example-poster-version"
  }
}
```

- Require schema version 1, a UUID `jobId`, positive integer `productId`, known operation and `source`. Allow optional positive `variantId` only for `product_image`. Allow `poster` only for `product_video`; omit it to generate a screenshot. For poster-only replacements the image is `source`. Laravel retains the target media ID and business attributes.
- Configure `INPUT_BUCKET` and `OUTPUT_BUCKET` on the function, not in the event. Require exact keys under `staging/products/{productId}/{jobId}/` with `source` or `poster` as the stem and an allowed extension. Reject unknown fields, invalid combinations, null versions, traversal, extra path segments and mismatched content. Never accept caller-controlled output paths.
- Store a versioned JSON Schema and valid/invalid request and response fixtures in `contracts/v1/`. Both repositories should test against the same fixtures.

**Success schema** (compact notation; each map must contain all eight keys):

```text
Asset = {path: string, screenSize: string, width: int, height: int, mimeType: string, bytes: int}
Sizes = {xxs: Asset, xs: Asset, sm: Asset, md: Asset, lg: Asset, xl: Asset, xxl: Asset, full: Asset}
Success = {schemaVersion: 1, jobId: string, operation: string, success: true, result: Result}
Result for product_video        = {video: Asset, posters: Sizes, posterSource: "generated" | "custom"}
Result for product_image        = {images: Sizes}
Result for product_video_poster = {posters: Sizes, posterSource: "custom"}
```

Example `result.video`:

```json
{
  "path": "public/products/42/video/xl/d02aa1f3-069c-462a-b311-b620ad332f90.mp4",
  "screenSize": "xl",
  "width": 1920,
  "height": 1080,
  "mimeType": "video/mp4",
  "bytes": 12400836
}
```

`path` is a raw S3 key, not a URL. Each size key must agree with `screenSize`. Report measured output dimensions, MIME and bytes, not the input metadata. Require positive dimensions and file sizes. No partial success.

**Handled failure example:**

```json
{
  "schemaVersion": 1,
  "jobId": "d02aa1f3-069c-462a-b311-b620ad332f90",
  "operation": "product_video",
  "success": false,
  "error": {
    "code": "PROCESSING_BUDGET_EXCEEDED",
    "stage": "encode",
    "message": "Video exceeds the processing budget.",
    "retryable": false
  }
}
```

Return handled failures as a typed response with a nil Go error; allow missing correlation fields only for malformed requests. A hard timeout, crash or transport failure may produce no envelope. The caller must check SDK exceptions, `FunctionError`, JSON validity, version, expected job/operation, `success` and complete result shape. An HTTP 200 alone is not success.

## 2. Implement the processing profiles

### Video

- Accept MP4 up to **200 MiB**. Use `ffprobe` JSON to validate the container, actual video stream, duration, frame rate, dimensions, aspect ratio, rotation and optional audio. Exclude attached cover art. Reject missing/invalid streams before transcoding.
- Encode **once** to MP4. Honor rotation, preserve display aspect ratio, fit within **1920 x 1080** without upscaling, and produce even dimensions. Normalize to square pixels without stretching. Use `libx264`, CRF 23, preset `medium`, `yuv420p`, optional first audio stream encoded as AAC at 128 kb/s, and `+faststart`. Omit subtitles, data streams and unnecessary source metadata. Silent inputs remain silent.
- Probe the encoded file again. Require decodable video with the expected codec, dimensions and audio policy. `xl` is a storage label, **not** a 357 px video resize. All database sizes reuse the same video key.
- A supplied poster takes precedence. If invalid, fail explicitly rather than silently substituting a frame. Otherwise extract one JPEG from the **source** at 1 second. For clips at or below 1 second, or when seeking produces no frame, try the first decodable frame. Check the file exists, is nonempty and decodes even if FFmpeg exits successfully. If neither attempt works, return `POSTER_FAILED`. The JPEG is temporary; only the WebPs go to S3.

### Product images and posters

Use one libvips pipeline for supplied images, custom posters and generated frames.

| Label | xxs | xs | sm | md | lg | xl | xxl | full |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| Width in pixels | 76 | 168 | 193 | 238 | 293 | 357 | 500 | Native |

- Allow JPEG, PNG, GIF and BMP product images up to **100 MiB**, with a minimum product image width of 500 px. Apply the same byte cap to uploaded posters, without the minimum width. Support those image formats plus WebP for custom posters; document this explicit allowlist for Laravel, whose current poster validation only checks file and size.
- Inspect headers and bound decoded pixels before expanding images. Use the first frame for animated GIFs. If the packaged libvips lacks a BMP loader, decode a validated BMP to a temporary PNG with the bundled FFmpeg. Normalize orientation before stripping metadata, preserve alpha and aspect ratio, and never crop. Check the actual output dimensions. For small posters keep all labels, limiting resize width to the source width.
- Encode `full` as WebP at quality 85 with metadata stripped. For thumbnails use the pinned libvips WebP encoder default with metadata stripped, matching the existing resize policy. Use width-only sizing (e.g. `vipsthumbnail --size 238x`), not a square bounding box. Create each size from the source, not a smaller derivative. No `original` output.

### S3 layout and safe retries

Use the same basename for all sizes of one upload so filename-based gallery grouping still works. Use a new UUID for every replacement, but reuse it for retries.

```text
Video:         public/products/{productId}/video/xl/{jobId}.mp4
Poster:        public/products/{productId}/video/{size}/video_poster/{jobId}.webp
Product image: public/products/{productId}/image/{size}/{jobId}.webp
Variant image: public/products/{productId}/variants/{variantId}/image/{size}/{jobId}.webp
```

- Stream S3 reads to disk and file uploads to S3. Enforce byte limits both on version-specific object metadata and during transfer. Set the correct `Content-Type` and encryption per bucket policy. The `public/` key prefix does not imply a public ACL.
- Derive a request fingerprint from the normalized operation, identifiers, source keys/versions and processing profile version. Store it and measured output metadata on each object. Use conditional `PutObject` with `If-None-Match: *`. On an existing key, verify the stored fingerprint, type, size and dimensions before reuse; mismatches are `OUTPUT_CONFLICT`. Handle concurrent writes by rechecking the winning object. Only return success after verifying the complete set. A retry can reuse matching outputs and finish missing ones.
- Laravel publishes only the current job's complete result, once. A stale result cannot replace newer media. Retain old media until commit. Expire staging versions after the retry window; reconcile abandoned outputs against Laravel references before deletion. Never apply an expiry rule to live product media.

## 3. Build the Go project and Lambda container

Suggested new repository layout:

```text
cmd/processor/main.go           Lambda startup, configuration, AWS clients
internal/processor/             Typed event, validation, workflow, errors and manifest
internal/media/                 Probe, transcode, frame extraction and WebP operations
internal/storage/               Versioned S3 reads and conditional writes
contracts/v1/                   Schemas and examples
testdata/                       Small generated media fixtures / fixture recipes
go.mod, go.sum, Dockerfile, .dockerignore, README.md
```

Use `github.com/aws/aws-lambda-go/lambda` (`lambda.Start` with a context-aware handler), AWS SDK for Go v2 `config` and `service/s3`, and the standard library for JSON, structured logging, subprocesses and temporary files. Reuse SDK clients across invocations, never per-job data. Run native tools via `exec.CommandContext` with fixed executables and separate arguments, no shell or user flags. Use generated local filenames, disable FFmpeg stdin and external network protocols, bound stderr and kill subprocesses on cancellation.

**Dockerfile blueprint for the new repository** (not a separate file in this planning step). Use a Debian runtime so FFmpeg, ffprobe, libvips and their shared libraries come from the same distribution. The Go Lambda package implements the Runtime API; no web adapter, custom polling loop or Lambda layer is needed.

```dockerfile
ARG GO_IMAGE
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -trimpath -tags lambda.norpc \
    -ldflags="-s -w" -o /out/processor ./cmd/processor

FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates ffmpeg libvips-tools \
 && rm -rf /var/lib/apt/lists/* \
 && ffmpeg -version && ffprobe -version && vips --version \
 && command -v vipsthumbnail && command -v vipsheader
COPY --from=build --chmod=755 /out/processor /usr/local/bin/processor
ENTRYPOINT ["/usr/local/bin/processor"]
```

- Supply `GO_IMAGE` as a pinned official Go builder matching `go.mod`. Pin both base images by digest for release and record native package versions. Keep build context free of credentials, local uploads and test artifacts. Verify the final image actually encodes H.264/AAC, extracts JPEGs, and reads/writes WebP; version checks alone are insufficient. Review codec distribution licenses.
- Build one architecture: `docker buildx build --platform linux/amd64 --provenance=false --build-arg GO_IMAGE="$GO_IMAGE" --load -t product-media:local .` Use Lambda `x86_64`. Run locally with the matching AWS Lambda Runtime Interface Emulator mounted externally, a read-only root, writable `/tmp` and an unprivileged user. Do not ship the emulator.
- Push the tested image to private ECR in the function's Region. Deploy by digest, publish a version, invoke through a stable alias and retain the previous version for rollback. Keep the full uncompressed image below 10 GB. Do not rely on moving an ECR tag to update Lambda.

## 4. Bound resources and handle failures

- Initial deployment profile for benchmarking: **4096 MB memory, 2048 MB ephemeral storage, 900-second configured timeout**. These are tuning choices, not a guarantee every 200 MiB input fits. The previous long-running PHP process timeout is not the Lambda budget.
- Use the actual invocation deadline minus a safety margin for cancellation and error reporting. Reserve time for output validation and S3 uploads before starting encoding. Check free `/tmp` space for sources, intermediates, outputs and headroom. Use a unique temporary directory per invocation; clean it on all normal exits and account for leftovers after abrupt termination. Limit native threads and process derivatives sequentially initially.
- Benchmark the deployed image on representative resolutions, durations, frame rates and still-image pixel counts. Before release, set and test explicit maximum decoded pixels, video duration/frame workload and output byte budgets from these measurements. Reject unsupported work early; stop over-budget processing with `PROCESSING_BUDGET_EXCEEDED`. **No fallback compute service or automatic quality downgrade.**
- Fail without retry for invalid media, unsupported formats, exceeded limits, deterministic codec failures, conflicting outputs and permission/configuration errors. Retry transient S3/network failures and Lambda throttling with bounded backoff and jitter in the Laravel job. Avoid multiplied SDK and queue retries. For an ambiguous disconnect, retry with the same input versions and job ID. Surface exhausted failures; never publish placeholders as completed media.
- Keep the synchronous connection alive. Configure `Lambda timeout < SDK read timeout < Laravel job/worker timeout < queue retry_after or visibility timeout`, allowing for cold start, transfer and database work. The existing 90-second Redis retry setting is insufficient for this profile. Use a dedicated worker configuration and verify intermediate network idle timeouts before cutover.
- IAM: Laravel may stage inputs and invoke only the intended alias. Lambda may read specific input versions, write and inspect output objects under approved prefixes, emit CloudWatch logs, and use only the necessary KMS permissions if applicable. No database credentials, bucket-wide deletion or embedded AWS keys. Restrict concurrency to protect storage and cost.
- Log job ID, AWS request ID, operation, stage, elapsed time, input/output bytes, dimensions and stable error codes. Omit file contents and credentials. Monitor Lambda errors, throttles, duration, memory, disk pressure and application-level failures; handled errors need their own metric.

## 5. Laravel handoff (separate future change)

The Go repository delivers the contract, not PHP changes. This mapping is sufficient to implement the adapter later:

| Current responsibility | Future boundary |
| --- | --- |
| `ProductVideoUploadController` | Keep authorization, validation, placeholders and alt-only updates in Laravel. Stage the video and optional poster together; do not dispatch competing poster work. |
| `ProductVideoUploadJob` | Invoke Lambda once; validate and apply the manifest transactionally through the repository. Reuse `result.video` for each size, overriding the row's `screenSize`. Map each poster's `path`, `width`, `height` to `video_poster`, `video_poster_width`, `video_poster_height`. Emit `ProductVideoProcessed` once after commit. |
| `ProductVideoUploadService`, `VideoUploadAction`, `VideoProcessingService` | Replace local probing, compression, screenshot and upload with `product_video`. No local `screenshotPath` crosses the boundary. |
| `ImageProcessingService`, image and poster upload actions | Apply the `images` or `posters` size map. Preserve variant scoping, the `full` gallery entry and CDN URL generation in Laravel. Poster-only replacement leaves video fields untouched. |

**Compatibility gate:** the current image endpoint returns a processed `xxl` row and custom poster handling can return an `xl` row immediately. A queued invocation cannot promise those completed outputs in the initial response. Keep those routes on their current implementation until a pending/completion contract is agreed and tested with the admin client. Do not silently change their response shape. Roll out video first behind a switch, suppress duplicate local processing, and compare staging outputs before enabling each remaining workflow.

## 6. Implementation todos and acceptance gates

| ID | Work | Depends on | Done when |
| --- | --- | --- | --- |
| `contract` | Define v1 schemas, size profiles, examples and error codes | - | Fixtures cover all three operations, invalid combinations and missing sizes. |
| `runtime` | Scaffold Go handler and build the Dockerfile | - | Final image runs under the emulator and passes real native codec smoke checks. |
| `storage` | Implement S3 staging reads, output keys and idempotency | `contract` | Version mismatch, partial upload, concurrent retry and conflict tests pass. |
| `media` | Implement probe, MP4, screenshot and WebP pipelines | `contract`, `runtime` | Fixture outputs meet the media checks below. |
| `handler` | Connect workflows, deadlines, error envelopes and logging | `storage`, `media` | End-to-end invocations return complete manifests or explicit failures. |
| `release` | Deploy staging image, benchmark limits and document caller setup | `handler` | Direct SDK invocation, resource limits, retry behavior and alias rollback verified in AWS. |

**Verification in the new repository:**

1. Run `go test ./...` and `go vet ./...`. Include table-driven contract, validation, S3 key, error classification and retry tests.
2. Run real tools inside the final image. Check a 3840 x 2160 input becomes 1920 x 1080, 640 x 360 stays unchanged, portrait/rotated and odd dimensions preserve display shape with even output dimensions, and a silent clip has no invented audio. Probe H.264/AAC and fast-start output. Use distinguishable frames to verify the 1-second selection, short-clip fallback and custom poster precedence.
3. Verify **9 objects** for video, **8** for product image and **8** for poster-only. Decode every WebP, check exact labels, dimensions, transparency, orientation, stripped metadata, MIME, basename and paths. Include variant images, GIF, BMP and a small poster. Confirm no temporary JPEG or `original` is published.
4. Exercise corrupt/truncated inputs, missing S3 versions, excessive pixel counts, byte limits at and just above each cap, low disk, forced deadline, denied access, upload interruption and repeated invocations. Verify no partial success or overwritten prior media.
5. Invoke the published staging alias using real private S3 fixtures and `RequestResponse`. Record latency, memory and disk peaks and lock the admission limits. Simulate a lost response and stale replacement; demonstrate safe replay and rollback. Document the caller's timeout settings and sample payloads in the new repository.

References: [Go Lambda container images](https://docs.aws.amazon.com/lambda/latest/dg/go-image.html), [Lambda Invoke API](https://docs.aws.amazon.com/lambda/latest/api/API_Invoke.html), [Lambda quotas](https://docs.aws.amazon.com/lambda/latest/dg/gettingstarted-limits.html), [S3 conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html), [libvips thumbnail sizing](https://www.libvips.org/API/current/using-vipsthumbnail.html).
