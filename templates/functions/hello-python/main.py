# Hello world: answers every request with a little JSON.
#
# Each request to the function's address runs this. `event` describes the request: its path
# (event["rawPath"]), headers, query string (event["queryStringParameters"]) and body (event["body"]).
# What you return becomes the answer: a status code, headers and a body.
import json


def handler(event, context):
    return {
        "statusCode": 200,
        "headers": {"content-type": "application/json"},
        "body": json.dumps({
            "message": "Hello from MaizeHost",
            "path": event.get("rawPath") or "/",
        }),
    }
