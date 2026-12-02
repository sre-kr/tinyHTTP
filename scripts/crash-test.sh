#!/bin/sh
set -eu

project=tinyhttp-crash-$$
compose() {
    docker compose -p "$project" "$@"
}

cleanup() {
    compose --profile test --profile crash-test down --rmi local
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

health() {
    compose exec -T crash-test /tinyhttp -healthcheck
}

uptime() {
    printf '%s\n' "$1" | sed -n 's/.*"uptime_seconds":\([0-9][0-9]*\).*/\1/p'
}

compose build tests
compose up -d --build --wait crash-test
container=$(compose ps -q crash-test)
before_restarts=$(docker inspect --format '{{.RestartCount}}' "$container")

# Give Docker time to monitor the initial process and measure a distinct uptime.
sleep 10
before=$(health)
before_uptime=$(uptime "$before")
printf 'Before crash: %s\n' "$before"

# The server exits on its own. The client runs in a separate container.
compose run --rm -T --no-deps tests wget -q -T 5 -O /dev/null --post-data=crash http://crash-test:8080/debug/crash

attempt=0
while [ "$attempt" -lt 30 ]; do
    restarts=$(docker inspect --format '{{.RestartCount}}' "$container")
    if [ "$restarts" -gt "$before_restarts" ] && after=$(health 2>/dev/null); then
        after_uptime=$(uptime "$after")
        printf 'After restart: %s\n' "$after"
        if [ "$after_uptime" -lt "$before_uptime" ]; then
            printf 'Recovered in the same container (restart count %s → %s).\n' "$before_restarts" "$restarts"
            exit 0
        fi
        printf 'Expected uptime to decrease after restart.\n' >&2
        exit 1
    fi
    attempt=$((attempt + 1))
    sleep 1
done

printf 'The container did not restart and become ready in time.\n' >&2
compose logs --tail 20 crash-test >&2
exit 1
