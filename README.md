# Product media processor

A standalone Go AWS Lambda that takes one versioned, private S3 upload and returns a JSON manifest. Laravel invokes it synchronously from a queue worker; the browser does not wait for video processing. The function has no database, HTTP endpoint, webhook, or S3 event trigger.

| Operation | Input | Published objects |
| --- | --- | --- |
| `product_video` | MP4; optional custom poster | One H.264 MP4 (AAC only if the input has audio) and eight WebP posters |
| `product_image` | JPEG, PNG, GIF or BMP | Eight WebPs for a product or variant |
| `product_video_poster` | JPEG, PNG, GIF, BMP or WebP | Eight WebP posters; does not read or write the video |

Uploaded video posters use the same allowlist as poster-only replacements. For video without a poster, the processor takes a frame from the source at one second, falling back to the first decodable frame. A supplied but invalid poster fails the job. GIFs use the first frame; BMP is converted with FFmpeg before libvips runs. WebP output preserves transparency, applies orientation where present and strips metadata. The `xxs` through `xxl` widths are 76, 168, 193, 238, 293, 357 and 500 pixels, without upscaling; `full` keeps native dimensions. The video's `xl` is a storage label, not a thumbnail width. Video normalizes right-angle rotation and sample aspect ratios from 1:16 through 16:1 to square pixels; it rejects unsupported display transforms.

## Contract and caller

- Share the [request schema](contracts/v1/request.schema.json), [response schema](contracts/v1/response.schema.json), [request examples](contracts/v1/requests.json) and [response examples](contracts/v1/responses.json) with the Laravel adapter. Every example contains a `payload` and identifies whether it should validate.
- Authorize the upload in Laravel. Allocate a new UUID for each new upload or replacement, stage under `staging/products/{productId}/{jobId}/source.{ext}` (optionally `poster.{ext}`) and save the S3 `VersionId` of each object. Invoke only after the staging uploads and the database transaction have succeeded. Reuse the same job ID and exact object versions on retries.
- Invoke a published alias using `RequestResponse`. Treat SDK exceptions, `FunctionError`, malformed JSON, mismatched schema/job/operation, and incomplete manifests as failures even if the API reports 200. Only use the complete, successful manifest to publish media. Keys in the manifest are not URLs.
- Laravel checks that the result still belongs to the current job before committing it once. Keep old media until commit. Reuse the single video key for all database size records. A poster-only replacement must not modify video fields. Roll out video first; keep image/poster routes on their current behavior until the admin client supports pending/completion instead of immediate processed rows.

All derivatives share a basename. The `public/` key namespace does not grant public access:

```text
public/products/{productId}/video/xl/{jobId}.mp4
public/products/{productId}/video/{size}/video_poster/{jobId}.webp
public/products/{productId}/image/{size}/{jobId}.webp
public/products/{productId}/variants/{variantId}/image/{size}/{jobId}.webp
```

Uploads use `If-None-Match: *`, then confirm each object's fingerprint, MIME type, length, dimensions and size label. A retry regenerates local derivatives, reuses matching objects and finishes missing ones. Conflicting objects are never overwritten. These destination prefixes must be write-protected against other publishers; use lifecycle rules for staging versions only, and reconcile abandoned outputs against Laravel references before deleting them.

## Development and container verification

Requires Go 1.27.5 or newer on Linux and Docker Buildx. No native tooling is required for the default Go suite. The `verify` image stage runs generated media tests and a versioned-read/conditional-write replay test against a loopback S3 stub using the release image's native libraries.

```sh
go test ./...
go vet ./...
docker buildx build --platform linux/amd64 --provenance=false --target verify --load -t product-media:verify .
docker buildx build --platform linux/amd64 --provenance=false --load -t product-media:local .
docker run --rm --entrypoint /usr/bin/cat product-media:local /usr/share/product-media/packages.txt
```

The [Dockerfile](Dockerfile) pins amd64 base image digests and core codec packages. All installed package versions are recorded in the image. Keep the final release digest and package manifest together, rerun the `verify` target when updating media tools and bump the processing profile when a change can alter output. Complete in-flight retries on the previous profile before cutover. Review the distribution licenses included in `/usr/share/doc` before distributing the image.

For a local Runtime Interface Emulator check, download the official `linux/amd64` `aws-lambda-rie` into a directory outside the checkout and make it executable. The emulator is mounted, not shipped:

```sh
docker run --rm --read-only --tmpfs /tmp:rw,nosuid,nodev,size=2g,mode=1777 \
  -p 127.0.0.1:9000:8080 \
  -e AWS_REGION=us-east-1 -e INPUT_BUCKET=local-input -e OUTPUT_BUCKET=local-output \
  --mount "type=bind,src=$HOME/.aws-lambda-rie/aws-lambda-rie,dst=/aws-lambda-rie,readonly" \
  --entrypoint /aws-lambda-rie product-media:local /usr/local/bin/processor
```

From another terminal:

```sh
curl -fsS -H 'Content-Type: application/json' --data '{}' \
  http://127.0.0.1:9000/2015-03-31/functions/function/invocations
```

Expect a typed `INVALID_REQUEST` response, not a Lambda runtime exception. This smoke check needs no AWS credentials.

## AWS staging and release

Configure a Linux `x86_64` container Lambda with **4096 MB memory**, **2048 MB ephemeral storage** and **900 s timeout** as the starting profile. Put the verified image in private ECR in the function Region, record the digest, and deploy that digest. Publish a version, point the staging alias at it and retain the previous version for rollback. The full uncompressed image must be smaller than 10 GB. Configure reserved concurrency before enabling callers.

Set `INPUT_BUCKET` (versioning enabled), `OUTPUT_BUCKET` (private and with default encryption), and optionally `OUTPUT_KMS_KEY_ID` if the destination policy requires an explicit SSE-KMS key. Give Laravel staging write permission and invoke permission on the intended alias. Give Lambda `s3:GetObjectVersion` on approved staging objects, and `s3:PutObject` and `s3:GetObject` on approved output objects; `HeadObject` uses `s3:GetObject`. Scope KMS decrypt and data-key permissions to the correct keys and workflows, and allow CloudWatch logs. No delete, public ACL, database access or static AWS credentials are needed.

Starter limits (not yet benchmarked in AWS):

| Limit | Value |
| --- | --- |
| Staging size per object | 200 MiB MP4; 100 MiB per image/poster |
| Product minimum width | 500 px after orientation |
| Decoded image | 40 million pixels; max 16,383 px/side |
| Video admission | 300 s, 60 fps, 8,847,360 pixels/frame and 40 billion pixel-frames |
| Encoded outputs | Under 256 MiB MP4; under 32 MiB per WebP |
| Free `/tmp` at admission | 800 MiB still/poster; 1,300 MiB video |

Processing stops 55 s before the invocation deadline, leaving 45 s for verification of uploads plus a final 10 s for reporting. Native processes have bounded threads, output and file sizes. The service processes derivatives sequentially and cleans its invocation directory on normal exit; residual files after a hard termination reduce the available-space check for subsequent work. There is no fallback compute or quality downgrade.

Configure the worker so `Lambda timeout < SDK read timeout < Laravel job/worker timeout < queue retry_after or visibility timeout`. For staging, a starting example is **900 / 960 / 1,020 / 1,100 seconds** respectively; verify network idle timeouts and use a dedicated worker (the existing 90-second Redis setting is too short). Use bounded backoff with jitter for transient failures and ambiguous disconnects, preserving input versions. The function limits each S3 SDK request to two attempts. Surface exhausted failures rather than publishing placeholders.

Example direct invocation after uploading a source and substituting the actual identifiers in the payload:

```sh
jq '.[1].payload' contracts/v1/requests.json > /tmp/product-media-invoke.json
# Edit the payload to match the staged key and VersionId. Use an authorized staging alias ARN.
aws lambda invoke --function-name "$PROCESSOR_ALIAS_ARN" --invocation-type RequestResponse \
  --cli-binary-format raw-in-base64-out --cli-read-timeout 960 \
  --payload fileb:///tmp/product-media-invoke.json /tmp/product-media-result.json
jq . /tmp/product-media-result.json
```

Before release, verify authenticated SDK invocations against actual private, versioned S3 objects. Benchmark latency, peak memory and disk across representative media, confirm the admission limits, replay after a lost response, verify the caller refuses stale jobs, and practice rolling the alias back. Monitor Lambda errors, throttling, duration and memory, plus application failures separately (for example a CloudWatch Logs metric filter on the JSON message `media job failed` and its `code` field). Application logging includes correlation, stage, elapsed time, bytes and output dimensions, not source contents or credentials.

See the [starter plan](docs/plans/starter-plan.md) for the full acceptance criteria and Laravel handoff.
