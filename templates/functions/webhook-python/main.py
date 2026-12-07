# Webhook receiver: takes POSTs from another service and answers 204 (received, nothing to send back).
#
# Signatures: give the function a secret named WEBHOOK_SECRET (maizehost secrets set <function> WEBHOOK_SECRET)
# and every request must carry an x-signature header: the HMAC-SHA256 of the raw body made with that secret,
# as hex ("sha256=" in front is fine too). A request without a matching signature gets 401.
# Without WEBHOOK_SECRET, every POST is taken.
import base64
import hashlib
import hmac
import os


def handler(event, context):
    method = ((event.get("requestContext") or {}).get("http") or {}).get("method") or "POST"
    if method != "POST":
        return {"statusCode": 405, "headers": {"allow": "POST"}, "body": ""}

    # The body exactly as it was sent: the signature is made over these bytes.
    body = event.get("body") or ""
    raw = base64.b64decode(body) if event.get("isBase64Encoded") else body.encode("utf-8")

    secret = os.environ.get("WEBHOOK_SECRET")
    if secret:
        sent = (event.get("headers") or {}).get("x-signature", "")
        if sent.startswith("sha256="):
            sent = sent[len("sha256="):]
        expected = hmac.new(secret.encode("utf-8"), raw, hashlib.sha256).hexdigest()
        # compare_digest takes the same time wherever they differ, so the signature can't be guessed bit by bit.
        if not hmac.compare_digest(sent.encode("utf-8"), expected.encode("utf-8")):
            print("Turned away a webhook with a missing or wrong signature")
            return {"statusCode": 401, "body": ""}

    # Do your work here: save the event, start a job, tell someone. This example only logs its size.
    print(f"Received a webhook of {len(raw)} bytes")
    return {"statusCode": 204, "body": ""}
