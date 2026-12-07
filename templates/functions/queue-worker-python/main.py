# Queue worker: runs with a batch of messages from one of your queues.
#
#   event = {"queue": "jobs", "records": [{"id", "body", "attributes": {"sentAt", "receiveCount"}}]}
#
# When it finishes without an error, the whole batch is done and leaves the queue. When it raises, the batch
# stays: its messages come back after a short wait and are tried again (receiveCount goes up each time).
# After the queue's most tries, a message is held to one side, where you can look at it and send it back.


def handler(event, context):
    for record in event.get("records") or []:
        tries = (record.get("attributes") or {}).get("receiveCount") or 1
        print(f"Message {record.get('id')} from {event.get('queue')} (try {tries}): {record.get('body')}")

        # To see a retry, send a message whose body is "fail": it comes back until it's held.
        if record.get("body") == "fail":
            raise RuntimeError(f"Message {record.get('id')} asked to fail")

        # Do your work for each message here.
