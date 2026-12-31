"use strict";

const byId = (id) => document.getElementById(id);
const form = byId("query");
const demoButton = byId("demo");
const browseButton = byId("browse");
const browseStatus = byId("browse-status");
const namespaceInput = byId("namespace");
const podInput = byId("pod");
const podNames = byId("pod-names");
const submitButton = form.querySelector('button[type="submit"]');
const report = byId("report");
const status = byId("status");
const error = byId("error");
let browseRequest;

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
  card.append(head, element("p", details.join(" · "), "muted details"));
  if (container.waiting?.reason || container.waiting?.message || container.nextStep) {
    const waiting = element("div", undefined, "waiting");
    waiting.append(element("strong", container.waiting.reason || "Current wait"));
    if (container.waiting.message) waiting.append(element("p", container.waiting.message));
    if (container.nextStep) waiting.append(element("p", container.nextStep));
    card.append(waiting);
  }
  const termination = [];
  if (container.termination) {
    const { reason, exitCode } = container.termination;
    if (reason) termination.push(reason);
    if (exitCode !== undefined) termination.push(`exit ${exitCode}`);
  }
  if (termination.length) card.append(element("p", `Last termination: ${termination.join(" · ")}`, "muted details"));
  card.append(element("p", container.diagnosis, "diagnosis"));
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

async function fetchJSON(url, signal) {
  const response = await fetch(url, { headers: { Accept: "application/json" }, signal });
  if (!response.headers.get("Content-Type")?.includes("application/json")) {
    throw new Error(`Unexpected server response (HTTP ${response.status}).`);
  }
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
  return data;
}

function clearPodSuggestions() {
  browseRequest?.abort();
  browseRequest = undefined;
  browseButton.disabled = false;
  podNames.replaceChildren();
  browseStatus.textContent = "";
  browseStatus.classList.remove("error");
}

async function browsePods() {
  if (!namespaceInput.reportValidity()) return;
  clearPodSuggestions();
  const request = new AbortController();
  browseRequest = request;
  browseButton.disabled = true;
  browseStatus.textContent = "Finding pods…";
  try {
    const query = new URLSearchParams({ namespace: namespaceInput.value.trim() });
    const { pods } = await fetchJSON(`/api/pods?${query}`, request.signal);
    if (browseRequest !== request) return;
    const options = document.createDocumentFragment();
    for (const name of pods) {
      const option = element("option");
      option.value = name;
      options.append(option);
    }
    podNames.replaceChildren(options);
    browseStatus.textContent = pods.length
      ? `${pods.length} pod(s) found. Use the Pod name field to see suggestions or type a name.`
      : "No pods found in this namespace. You can still enter a pod name manually.";
  } catch (failure) {
    if (browseRequest !== request) return;
    browseStatus.classList.add("error");
    browseStatus.textContent = `Could not list pods: ${failure.message} You can still enter a pod name manually.`;
  } finally {
    if (browseRequest === request) {
      browseRequest = undefined;
      browseButton.disabled = false;
    }
  }
}

async function load(url, message) {
  submitButton.disabled = true;
  demoButton.disabled = true;
  error.textContent = "";
  error.hidden = true;
  report.hidden = true;
  status.textContent = message;
  try {
    const data = await fetchJSON(url);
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

function startLocal() {
  byId("mode-label").textContent = "Local · Read-only";
  byId("inspect").hidden = false;
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    if (submitButton.disabled) return;
    const query = new URLSearchParams({
      namespace: namespaceInput.value.trim(),
      pod: podInput.value.trim(),
      logs: String(byId("logs").checked),
    });
    load(`/api/autopsy?${query}`, "Waiting for Kubernetes evidence…");
  });

  namespaceInput.addEventListener("input", clearPodSuggestions);
  browseButton.addEventListener("click", browsePods);
  demoButton.addEventListener("click", () => load("/api/demo", "Loading sample report…"));
  load("/api/demo", "Loading sample report…");
}

async function startDemo() {
  byId("mode-label").textContent = "Interactive demo · Synthetic data";
  byId("scenarios").hidden = false;
  const scenario = byId("scenario");
  status.textContent = "Loading sample incidents…";
  try {
    const reports = await fetchJSON("./scenarios.json");
    const showScenario = () => {
      render(reports[scenario.value]);
      status.textContent = `Showing: ${scenario.selectedOptions[0].textContent}.`;
    };
    showScenario();
    scenario.addEventListener("change", showScenario);
    scenario.disabled = false;
  } catch (failure) {
    error.textContent = `Could not load sample incidents: ${failure.message} Reload the page to try again.`;
    error.hidden = false;
    status.textContent = "";
  }
}

if (document.body.dataset.mode === "demo") {
  startDemo();
} else {
  startLocal();
}
