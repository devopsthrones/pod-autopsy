"use strict";

const byId = (id) => document.getElementById(id);
const form = byId("query");
const demoButton = byId("demo");
const submitButton = form.querySelector('button[type="submit"]');
const report = byId("report");
const status = byId("status");
const error = byId("error");

function element(tag, text, style) {
  const node = document.createElement(tag);
  if (style) node.className = style;
  if (text !== undefined) node.textContent = text;
  return node;
}

function renderContainer(container) {
  const card = element("article", undefined, "container");
  const head = element("div", undefined, "container-head");
  head.append(
    element("h4", container.name),
    element("span", container.confidence, `badge ${container.confidence}`),
  );
  const details = [container.kind, container.state, `${container.restarts} restart(s)`];
  if (container.termination) {
    const { reason, exitCode } = container.termination;
    if (reason) details.push(`Last termination: ${reason}`);
    if (exitCode !== undefined) details.push(`exit ${exitCode}`);
  }
  card.append(
    head,
    element("p", details.join(" · "), "muted details"),
    element("p", container.diagnosis, "diagnosis"),
  );
  if (container.previousLogs !== undefined) {
    const logs = element("details");
    logs.append(
      element("summary", "Previous logs"),
      element("pre", container.previousLogs || "(No output.)"),
    );
    card.append(logs);
  }
  return card;
}

function renderEvent(entry) {
  const row = element("li", undefined, entry.level);
  row.append(element("strong", entry.count > 1 ? `${entry.title} ×${entry.count}` : entry.title));
  const time = element("time", entry.at ? new Date(entry.at).toISOString().replace("T", " ").replace(/\.\d{3}Z$/, "Z") : "Time unavailable");
  if (entry.at) time.dateTime = entry.at;
  row.append(time);
  if (entry.detail) row.append(element("p", entry.detail, "muted event-detail"));
  return row;
}

function render(data) {
  byId("source").textContent = data.demo ? "SAMPLE REPORT · SYNTHETIC DATA" : "LIVE REPORT";
  byId("report-title").textContent = data.pod;
  byId("metadata").textContent = [data.namespace, data.node || "Not scheduled"].join(" · ");
  byId("phase").textContent = [data.phase || "Unknown", data.reason].filter(Boolean).join(" · ");

  const warnings = byId("warnings");
  warnings.replaceChildren(...data.warnings.map((warning) => element("li", warning)));
  warnings.hidden = data.warnings.length === 0;

  byId("containers").replaceChildren(
    ...(data.containers.length ? data.containers.map(renderContainer) : [element("p", "No container status recorded yet.", "empty")]),
  );
  byId("timeline").replaceChildren(
    ...(data.timeline.length ? data.timeline.map(renderEvent) : [element("li", "No timeline evidence available.", "empty")]),
  );
  report.hidden = false;
}

async function load(url, message) {
  submitButton.disabled = true;
  demoButton.disabled = true;
  error.textContent = "";
  error.hidden = true;
  report.hidden = true;
  status.textContent = message;
  try {
    const response = await fetch(url, { headers: { Accept: "application/json" } });
    if (!response.headers.get("Content-Type")?.includes("application/json")) {
      throw new Error(`Unexpected server response (HTTP ${response.status}).`);
    }
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    render(data);
    status.textContent = data.demo ? "Sample report loaded." : "Live report loaded.";
  } catch (failure) {
    error.textContent = `Could not load report: ${failure.message}`;
    error.hidden = false;
    status.textContent = "";
  } finally {
    submitButton.disabled = false;
    demoButton.disabled = false;
  }
}

form.addEventListener("submit", (event) => {
  event.preventDefault();
  if (submitButton.disabled) return;
  const query = new URLSearchParams({
    namespace: byId("namespace").value.trim(),
    pod: byId("pod").value.trim(),
    logs: String(byId("logs").checked),
  });
  load(`/api/autopsy?${query}`, "Waiting for Kubernetes evidence…");
});

demoButton.addEventListener("click", () => load("/api/demo", "Loading sample report…"));
load("/api/demo", "Loading sample report…");
