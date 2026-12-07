// Scheduled job: runs on its schedule (see maizehost.yaml), not when someone calls it.
//
// Anything it writes with console.log is in the function's logs (maizehost logs <function>).
// If it throws, the run counts as an error in the function's metrics and alerts.

exports.handler = async () => {
  console.log(`Scheduled job ran at ${new Date().toISOString()}`);

  // Do your regular work here: tidy up old records, send a report, call another service.
};
