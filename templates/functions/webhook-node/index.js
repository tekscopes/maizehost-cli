// Webhook receiver: takes POSTs from another service and answers 204 (received, nothing to send back).
//
// Signatures: give the function a secret named WEBHOOK_SECRET (maizehost secrets set <function> WEBHOOK_SECRET)
// and every request must carry an x-signature header: the HMAC-SHA256 of the raw body made with that secret,
// as hex ("sha256=" in front is fine too). A request without a matching signature gets 401.
// Without WEBHOOK_SECRET, every POST is taken.
const crypto = require("crypto");

exports.handler = async (event) => {
  const method = (event.requestContext && event.requestContext.http && event.requestContext.http.method) || "POST";
  if (method !== "POST") {
    return { statusCode: 405, headers: { allow: "POST" }, body: "" };
  }

  // The body exactly as it was sent: the signature is made over these bytes.
  const raw = event.body ? Buffer.from(event.body, event.isBase64Encoded ? "base64" : "utf8") : Buffer.alloc(0);

  const secret = process.env.WEBHOOK_SECRET;
  if (secret) {
    const sent = ((event.headers || {})["x-signature"] || "").replace(/^sha256=/, "");
    const expected = crypto.createHmac("sha256", secret).update(raw).digest("hex");
    if (!sameText(sent, expected)) {
      console.log("Turned away a webhook with a missing or wrong signature");
      return { statusCode: 401, body: "" };
    }
  }

  // Do your work here: save the event, start a job, tell someone. This example only logs its size.
  console.log(`Received a webhook of ${raw.length} bytes`);
  return { statusCode: 204, body: "" };
};

// Compares two texts in the same time wherever they differ, so the signature can't be guessed bit by bit.
function sameText(a, b) {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && crypto.timingSafeEqual(x, y);
}
