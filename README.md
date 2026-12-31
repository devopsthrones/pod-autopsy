# Pod Autopsy

Pod Autopsy is a local, read-only web app for answering **why did this Kubernetes container restart?** It combines pod status, events, and optional previous logs in one evidence report.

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

## Access and privacy

| Kubernetes resource | Required verb | Purpose |
| --- | --- | --- |
| `pods` | `get` | Fetch pod status |
| `pods` | `list` | Populate suggestions when you click **Find pods** (optional) |
| `events` (core API) | `list` | Fetch events filtered by pod UID |
| `pods/log` | `get` | Fetch previous logs when opted in |

If you can read a pod but cannot list pods, enter its name manually; inspection does not require list access to pods. Events or logs denied by RBAC show as warnings so the pod report remains useful. Logs are off by default and requests are limited to 60 lines and 8 KiB per restarted container. Reports are not persisted or sent to third-party services, but live evidence may contain sensitive material. The server binds only to `127.0.0.1`; do not expose it through a proxy or use it on an untrusted shared machine. It uses the same credentials as your local `kubectl`.

## Limits

This is a point-in-time report, not an incident archive. Kubernetes may expire events and retains limited termination history. Aggregated events show their latest observation. Termination reasons are reported by Kubernetes; the app does not scrape Linux cgroups, use a node agent, or infer OOM from an exit code alone.

## Development

```sh
go test ./...
go vet ./...
```

The UI is plain HTML, CSS, and JavaScript. No package install or separate frontend build is needed. For a local preview without production access, use the sample report.

## License

[MIT](./LICENSE)
