// Queue worker: runs with a batch of messages from one of your queues.
//
//   event = { queue: "jobs", records: [{ id, body, attributes: { sentAt, receiveCount } }] }
//
// When it finishes without an error, the whole batch is done and leaves the queue. When it throws, the batch
// stays: its messages come back after a short wait and are tried again (receiveCount goes up each time).
// After the queue's most tries, a message is held to one side, where you can look at it and send it back.

exports.handler = async (event) => {
  for (const record of event.records || []) {
    const tries = (record.attributes && record.attributes.receiveCount) || 1;
    console.log(`Message ${record.id} from ${event.queue} (try ${tries}): ${record.body}`);

    // To see a retry, send a message whose body is "fail": it comes back until it's held.
    if (record.body === "fail") {
      throw new Error(`Message ${record.id} asked to fail`);
    }

    // Do your work for each message here.
  }
};
