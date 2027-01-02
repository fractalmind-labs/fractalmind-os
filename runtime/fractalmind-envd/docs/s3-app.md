# Small S3 objects over Envd

The optional S3 app lets one worker use a bucket on a second worker through
their existing authenticated WebSockets. The client exposes a private Unix
socket. Only the store connects to its own S3 service at `127.0.0.1:8333`.
The URL used by curl supplies the signed Host header. Always pass the Unix
socket to curl on the client.

This feature defaults to off. It is for non-chain workers with pinned WSS
coordinator identities. Chain admission requires a separate application
authorization policy and is unsupported here.

## Scope

* Use one dedicated S3 account with permission for the chosen bucket and
  prefix. The S3 service validates SigV4 and enforces its own account policy.
  The workers validate the operation shape, scope and payload digest.
* GET, HEAD and conditional PUT accept up to 256 KiB per object. Verify the
  store enforces `If-None-Match: *` on a disposable key before using PUT for
  real data. A second PUT must fail and the first value must be unchanged.
* ListObjectsV2 returns a single page of at most 100 keys. Supply exactly
  `list-type=2&max-keys=N&prefix=...` in that order. Encode slashes in the
  prefix as `%2F`. Use a narrower prefix if a result is truncated.
* Keys are slash-separated ASCII segments starting with a letter, digit,
  underscore or hyphen. Subsequent characters may also include dots. The key
  limit is 512 bytes. Multipart uploads, copies, deletes, presigned URLs,
  session tokens, metadata headers and redirects are unsupported.
* Both workers need the same bucket (lowercase, 3–63 characters, starts
  with a letter, letters/digits/hyphens only) and prefix ending with a slash.
  Use path-style SigV4 for `us-east-1` and the S3 service.

## Compatibility with existing management settings

Check the management API and active worker policies before upgrading. An
omitted `security.require_signed_commands` defaults to requiring signatures.
An older coordinator may have accepted legacy commands such as `status` with
only a bearer token. Reusing its file unchanged can therefore return HTTP 410.
Preserve existing signature requirements. Do not disable them to enable S3
or to hide an HTTP route.

An authenticated non-chain coordinator already operating in explicit legacy
command mode can set `coordinator.omit_desktop_status: true` to keep the older
desktop route set. This leaves the desktop ICE and offer routes unchanged and
omits only `GET /api/sentinels/{id}/desktop/status`. An authorized request for
that missing route returns 404. This option does not change the management
command named `status`. It defaults to false. Startup rejects the option
without a coordinator API token, a control signing identity and explicit
legacy command mode, or when using chain or device authorization.

### Optional management compatibility

Both options below default to off. They require a signed, non-chain control
connection and leave the S3 pair and command authorization unchanged.

* For one older management worker, set `coordinator.legacy_worker.address`
  to its independently verified signing address and
  `coordinator.legacy_worker.hostname` to its exact name. The worker must
  still authenticate and pass admission. Only that worker may report an
  empty string for `host_id` in registration and ordinary heartbeats.
  Missing or null fields fail. It cannot be an S3 endpoint. Management
  requests may use the reserved name. The list entry for this
  worker retains its old name in `id` and its signing address in `host_id`.
  Single-worker details use the signing address in both fields. Match
  `host_id` across views. Check the heartbeat timestamp independently
  before enabling automation after an upgrade or rollback.
* To receive larger management replies, list up to three full signing
  addresses in `coordinator.large_result_workers`. On each updated worker
  set `gateway.large_result_worker` to its own matching signing address and
  pin the coordinator on WSS. Only a response for an outstanding command on
  its original registered connection can exceed 1 MiB. The 2 MiB limit
  includes the envelope, JSON escaping and final newline. Commands and
  desktop signals retain their 1 MiB limit. An updated worker reports an
  unknown outcome if the encoded result exceeds its budget. An older
  sender may disconnect. Verify the original operation before considering
  a retry.

## Configuration

Use the version containing this feature on all three nodes. Keep the existing
Host signing keys. Check both worker IDs against their registered signing
addresses and independently verify `gateway.coordinator_address` on each
worker. Use a `wss://` gateway URL with a trusted TLS certificate.

On each worker, create a private directory and generate a dedicated application
key once. Choose an absolute path without symlinks. The command creates a new
0600 file and prints only its public key. Verify the public keys independently
and exchange only those public keys.

```sh
mkdir -m 700 "$HOME/.envd-s3"
envd s3-keygen "$HOME/.envd-s3/key"
```

Add the following section to the coordinator configuration. Replace all
placeholders with full addresses or paths. Host IDs are `0x` followed by
64 lowercase hexadecimal digits.

```yaml
s3_app:
  role: coordinator
  client_id: "<client signing address>"
  store_id: "<store signing address>"
```

On the client worker, use the same IDs and its own private file.

```yaml
s3_app:
  role: client
  client_id: "<client signing address>"
  store_id: "<store signing address>"
  private_key_file: /home/example/.envd-s3/key
  peer_public_key: "<store app public key>"
  socket: /home/example/.envd-s3/client.sock
  bucket: sample
  prefix: quant/
```

On the store worker, use the client section with `role: store`, its own
private file and the client's app public key. Omit `socket`. The client
directory must be 0700 and the socket path must be unused. Normal session
shutdown removes the socket. After a crash, check the owning process before
removing a stale socket. Remove the configuration section and restart the
respective Envd service to disable the feature.

## Client example

Use curl with SigV4 and Unix socket support. Supply a private 0600 curl
configuration containing only the dedicated S3 `user` setting. Keep it out
of shell history, logs and version control. The example uses a small existing
file and a new unique object key.

```sh
s3() {
  curl -q --config "$HOME/.envd-s3/account.curl" --noproxy '*' \
    --unix-socket "$HOME/.envd-s3/client.sock" \
    --aws-sigv4 aws:amz:us-east-1:s3 --max-time 20 --fail --silent --show-error "$@"
}
base=http://127.0.0.1:8333/sample
key=quant/$(openssl rand -hex 16).bin
hash=$(openssl dgst -sha256 -r sample.bin | awk '{print $1}')
s3 -H 'If-None-Match: *' -H "x-amz-content-sha256: $hash" -T sample.bin "$base/$key"
s3 "$base/$key" -o sample.readback
cmp sample.bin sample.readback
s3 "$base/?list-type=2&max-keys=10&prefix=quant%2F"
```

Each worker handles one operation at a time. The coordinator queues up to
two frames toward the client so a late result can precede a new challenge.
It queues one frame toward the store. A full queue drops the incoming frame.
The writer logs at most one overflow warning per connection. Queued frames
do not transfer to a replacement connection.

After a timeout, disconnect or ambiguous PUT response,
read the original key with GET and compare the complete length and SHA-256
with the source. A match confirms the content at read time. Different content
is a conflict. An unavailable read or 404 while a write may still be in flight
leaves the outcome unknown. A HEAD length or 412 alone cannot confirm the
contents. Do not retry the write automatically.

The client waits up to 12 seconds from the start of the exchange. A store
request has its own six-second limit. Each WebSocket write has a two-second
deadline. A failed write closes that connection and the worker re-registers
without replaying the operation. Slow links can still exceed the write
deadline. These limits do not guarantee a minimum throughput.

## Wire behavior and tests

The coordinator routes `s3_v1` only between two currently registered signing
addresses. Each payload is a base64-encoded NaCl box with a random 24-byte
nonce prepended. Encrypted messages bind the version, both identities,
operation stage and random request ID. The store issues a fresh challenge
valid for up to 12 seconds from issuance, including time in transit. It
consumes the challenge before the S3 request. Disconnecting discards local
session state. The peer may still have an unused challenge. A new valid hello
replaces that challenge immediately, even for the same ID. It cannot reset
an operation that already started. The coordinator can observe traffic sizes and timing and can drop
messages. The static application keys do not provide forward secrecy.

Run `make test-go MODULE=runtime/fractalmind-envd` from the repository root.
For the optional curl check, run the following in the Envd module with local
port 8333 free. The fixture uses synthetic contents and does not check the
backend's implementation of SigV4 or conditional writes.

```sh
ENVD_S3_CURL_TEST=1 go test -race -v -count=1 -run TestS3OverRegisteredWSS ./internal/coordinator
```
