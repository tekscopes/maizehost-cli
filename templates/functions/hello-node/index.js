// Hello world: answers every request with a little JSON.
//
// Each request to the function's address runs this. `event` describes the request: its path
// (event.rawPath), headers, query string (event.queryStringParameters) and body (event.body).
// What you return becomes the answer: a status code, headers and a body.

exports.handler = async (event) => {
  return {
    statusCode: 200,
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      message: "Hello from MaizeHost",
      path: event.rawPath || "/",
    }),
  };
};
