# Pod Autopsy

Pod Autopsy is a local, read-only web app for answering **why did this Kubernetes container restart?** It combines pod status, events, and optional previous logs in one evidence report.

**[Try the interactive demo](https://devopsthrones.github.io/pod-autopsy/)** — explore an OOM kill, a failed liveness probe, and an image pull failure using synthetic data. No cluster or installation required.

- See app, init, and ephemeral container status and restart counts.
- Separate current startup blockers from earlier terminations. For example, see why an image pull is blocked even if the container has never restarted.
- Distinguish an `OOMKilled` status from an exit code of `137` with no corroborating evidence.
- Correlate named liveness or startup probe restart events with a nearby termination without presenting the timing match as proof.
- Read the newest evidence first, including event repetition counts and optional previous logs.

## Run locally

Install [Go 1.23+](https://go.dev/dl/). Live inspections also require [kubectl](https://kubernetes.io/docs/tasks/tools/) on your `PATH` and a kubeconfig with access to the cluster.

```sh
go run .
```

Open <http://127.0.0.1:8080>. The built-in sample loads automatically and needs no cluster or `kubectl`. For a live report, enter a namespace and click **Find pods** to load suggestions in the **Pod name** field, or type a pod name directly. Then click **Run autopsy**. To pin the cluster context or change the port:

```sh
kubectl config get-contexts
go run . -context=my-cluster-context -port=8090
# Open http://127.0.0.1:8090
```

Find a pod using the same context:

```sh
kubectl --context=my-cluster-context get pods -n default
```

Use `go build -o pod-autopsy .` to create a standalone executable with the UI embedded. The executable still uses `kubectl` for live inspections.

## Run with Docker

```sh
docker build -t pod-autopsy .
docker run --rm -p 127.0.0.1:8080:8080 pod-autopsy
```

Open <http://127.0.0.1:8080> for the sample report. Keep the published port on `127.0.0.1`, and use the same host and container port. The app validates the browser's host and rejects requests for other addresses.

For live inspections, provide a read-only kubeconfig that the container user (UID `10001`) can read and whose API server is reachable from Docker. Use a self-contained kubeconfig with embedded certificate data; cloud exec credential helpers are not included in the image.

```sh
docker run --rm -p 127.0.0.1:8080:8080 \
  --mount type=bind,source="$HOME/.kube/pod-autopsy.yaml",target=/kubeconfig,readonly \
  -e KUBECONFIG=/kubeconfig pod-autopsy -context=my-cluster-context
```

The image includes `kubectl` 1.36.0. For a different cluster version, rebuild with `--build-arg KUBECTL_VERSION=vX.Y.Z`; `kubectl` should be within one minor version of the API server.

## Continuous integration

GitHub Actions runs the Go race tests, `go vet`, and a JavaScript syntax check on pull requests and pushes to `main`. It also builds the Docker image and starts it temporarily to check the UI, demo API, and bundled `kubectl`. CI does not use cluster credentials, publish images, or deploy to a remote host.

## Access and privacy

| Kubernetes resource | Required verb | Purpose |
| --- | --- | --- |
| `pods` | `get` | Fetch pod status |
| `pods` | `list` | Populate suggestions when you click **Find pods** (optional) |
| `events` (core API) | `list` | Fetch events filtered by pod UID |
| `pods/log` | `get` | Fetch previous logs when opted in |

If you can read a pod but cannot list pods, enter its name manually; inspection does not require list access to pods. Events or logs denied by RBAC show as warnings so the pod report remains useful. Logs are off by default and requests are limited to 60 lines and 8 KiB per restarted container. Reports are not persisted or sent to third-party services, but live evidence may contain sensitive material. The native app binds to `127.0.0.1`; with Docker, publish the port only on `127.0.0.1` on the host. Do not expose the app through a proxy or use it on an untrusted shared machine. It uses the credentials available to its `kubectl` process.

## Limits

This is a point-in-time report, not an incident archive. Kubernetes may expire events and retains limited termination history. Aggregated events show their latest observation. Termination reasons are reported by Kubernetes; the app does not scrape Linux cgroups, use a node agent, or infer OOM from an exit code alone.

## Development

```sh
go test ./...
go vet ./...
```

The UI is plain HTML, CSS, and JavaScript. No package install or separate frontend build is needed. For a local preview without production access, use the sample report.

The public demo reuses the dashboard, but swaps live inspection for static scenarios. Run `sh scripts/build-pages.sh` to assemble it in `dist/pages`. Serve that directory over HTTP to preview it. GitHub Pages must use **GitHub Actions** as its deployment source; the demo workflow publishes only the assembled static files from `main`.

## License

[MIT](./LICENSE)
