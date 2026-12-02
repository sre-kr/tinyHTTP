# tinyHTTP

A standard-library Go HTTP server. All steps work with Docker Compose. Make is optional.

## 1. Quickstart

```sh
make up  # or: docker compose up -d --build --wait
```

Startup waits for health. Open [localhost:8080](http://localhost:8080/) for `Hello from tinyHTTP!`. A cold build pulls the Go builder image.

To stop the service and remove its container and network, run `make down` or `docker compose down`.

## 2. Verify health and endpoints

```sh
make health  # or: docker compose exec -T tinyhttp /tinyhttp -healthcheck
```

`GET /healthz` returns HTTP `200` with JSON like the following. During graceful shutdown it returns `503` with `"status":"draining"` while in-flight requests finish.

```json
{"status":"ok","uptime_seconds":0}
```

## 3. Verify tests and self-healing

```sh
make test        # or: docker compose run --build --rm -T tests
make crash-test  # or: sh scripts/crash-test.sh
```

The crash test runs in a separate Compose project with `POST /debug/crash` enabled and no published ports. It triggers a nonzero process exit and checks that Docker restarts the same container and that health recovers. `uptime_seconds` resets to `0` when the new process starts. A delayed probe can see a higher value.

A failed `HEALTHCHECK` only marks the container unhealthy. `restart: on-failure` restarts it after a nonzero process exit. The normal service starts with the crash hook disabled.

## 4. What I’d change in production

- Use Kubernetes liveness probes to restart hung processes and readiness probes to remove unready instances from traffic.
- Remove `ALLOW_CRASH_TEST` and the HTTP crash hook. Exercise recovery with external fault injection, such as deleting a pod in a test environment.
