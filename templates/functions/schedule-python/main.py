# Scheduled job: runs on its schedule (see maizehost.yaml), not when someone calls it.
#
# Anything it prints is in the function's logs (maizehost logs <function>).
# If it raises an error, the run counts as an error in the function's metrics and alerts.
from datetime import datetime, timezone


def handler(event, context):
    print(f"Scheduled job ran at {datetime.now(timezone.utc).isoformat()}")

    # Do your regular work here: tidy up old records, send a report, call another service.
