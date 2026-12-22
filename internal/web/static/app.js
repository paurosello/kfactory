"use strict";

const $ = id => document.getElementById(id);
const paths = {
  gate: "M5 21V3h14v18M10 21V8h4v13M3 21h18",
  author: "M8 6l-6 6 6 6m8-12 6 6-6 6M14 4l-4 16",
  router: "M6 21v-6a4 4 0 0 1 4-4h4a4 4 0 0 0 4-4V3m-4 4 4-4 4 4M6 16V3M2 7l4-4 4 4",
  reviewer: "M12 2l8 3v6q0 7-8 11-8-4-8-11V5zM8 11l3 3 5-5",
  issue: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M11 12h2",
  activity: "M1 12h6l3-9 4 18 3-9h6",
  session: "M4 4h16v13H9l-5 4zM8 9h8m-8 4h5",
  arrow: "M5 19 19 5M6 5h13v13",
  check: "M5 12l5 5L20 7",
  fail: "M12 5v9m0 4v1",
};

function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "icon");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", paths[name] || paths.issue);
  svg.append(path);
  return svg;
}

function el(tag, cls, ...children) {
  const node = document.createElement(tag);
  node.className = cls;
  for (const child of children) {
    if (child != null) node.append(child);
  }
  return node;
}

function link(url, label) {
  if (!/^https?:\/\//i.test(url)) return el("span", "", label);
  const a = el("a", "", label, icon("arrow"));
  a.href = url;
  a.target = "_blank";
  a.rel = "noopener noreferrer";
  return a;
}

function tone(phase) {
  if (phase === "Failed") return "failed";
  if (phase === "Done") return "done";
  if (phase === "TurnSent" || phase === "SessionOpen") return "running";
  if (phase === "Pending" || phase === "Ready" || phase === "Retry") return "waiting";
  return "idle";
}

function phaseText(phase) {
  return phase === "TurnSent" ? "Working" : phase?.replace(/([a-z])([A-Z])/g, "$1 $2") || "Unknown";
}

function issueName(number) {
  return number ? "Issue #" + number : "Unassigned";
}

function time(at) {
  const date = new Date(at * 1000);
  const day = date.toDateString() === new Date().toDateString() ? "" :
    date.toLocaleDateString([], {month: "short", day: "numeric"}) + " ";
  return day + date.toLocaleTimeString([], { hour12: false });
}

function panel(title, symbol, count) {
  return el("section", "panel", el("h2", "", icon(symbol), title, el("span", "count", String(count))));
}

function empty(message) {
  return el("p", "empty", message);
}

let state, selected;
const filter = $("repo");

let page = 1;
const pageSize = 25;

function runTone(phase) {
  if (phase === "Merged" || phase === "Ready") return "done";
  if (phase === "NeedsHuman" || phase === "NeedsInput") return "failed";
  if (phase === "Running") return "running";
  if (phase === "Paused" || phase === "Waiting") return "waiting";
  return "idle";
}

// The reasons of an issue that waits its turn in a feature.
function reasonText(run) {
  const numbers = (run.waitsFor || []).map(n => "#" + n).join(", ");
  switch (run.reason) {
  case "WaitingForDependencies": return "waiting for " + (numbers || "other issues");
  case "WaitingForParent": return "waiting for the parent issue" + (run.parent ? " #" + run.parent : "");
  case "WaitingForSlot": return "waiting for another sub-issue to finish";
  case "WaitingForSubIssues": return "waiting for its sub-issues" + (numbers ? " " + numbers : "");
  }
  return run.reason && phaseText(run.reason);
}

function parentLink(base, run) {
  return el("div", "details", "Sub-issue of ", link(base + "/issues/" + run.parent, "#" + run.parent));
}

// One entry per run, with the runs of sub-issues under the latest run of their parent. The order
// of the runs is kept: an entry stands where its latest change stands. A sub-issue whose parent is
// not among the runs is an entry of its own.
function groupRuns(runs) {
  const latest = new Map();
  for (const run of runs) {
    if (!run.parent && !latest.has(run.issue)) latest.set(run.issue, {run, children: []});
  }
  const entries = new Set();
  for (const run of runs) {
    const parent = latest.get(run.parent);
    const own = latest.get(run.issue);
    if (run.parent && parent) {
      parent.children.push(run);
      entries.add(parent);
    } else {
      entries.add(own?.run === run ? own : {run, children: []});
    }
  }
  for (const entry of entries) entry.children.sort((a, b) => a.issue - b.issue);
  return [...entries];
}

function runSummary(run) {
  const box = el("div", "summary");
  const parts = [run.stage, reasonText(run), run.classification,
    run.decision && (run.decision.route + (run.decision.ready ? " · ready" : " · not ready"))];
  box.append(el("div", "summary-line", el("span", "pill " + runTone(run.phase),
    phaseText(run.phase)), parts.filter(Boolean).join(" · ")));
  const checks = run.checks;
  const evidence = Object.entries(run.reviews || {}).map(([role, verdict]) => role + " " + verdict);
  if (checks) evidence.unshift("Checks " + checks.passed + " passed, " + checks.failed +
    " failed, " + checks.pending + " pending" + (checks.skipped ? ", " + checks.skipped + " skipped" : ""));
  if (evidence.length) box.append(el("div", "details", evidence.join(" · ")));
  const stamps = [["Started", run.startedAt], ["Updated", run.lastTransitionAt],
    ["Handoff", run.firstHandoffAt], ["Deadline", run.deadline], ["Finished", run.completedAt]];
  const dates = stamps.filter(([, at]) => at).map(([label, at]) => label + " " + time(Date.parse(at) / 1000));
  if (dates.length) box.append(el("div", "details", dates.join(" · ")));
  return box;
}

function renderRuns() {
  const repo = state.repos.find(r => r.name === filter.value);
  const q = $("search").value.trim().toLowerCase();
  const phase = $("phase").value;
  const runs = (repo?.runs || []).filter(r => {
    if (phase === "Active" ? r.completedAt || ["Merged", "Closed"].includes(r.phase) :
      phase && phase !== r.phase) return false;
    return [r.title, r.id, r.head, r.mergeSHA, r.stage, r.reason, r.classification,
      reasonText(r), r.pullRequest && "PR #" + r.pullRequest, issueName(r.issue),
      r.parent && "Sub-issue of #" + r.parent]
      .filter(Boolean).join(" ").toLowerCase().includes(q);
  });
  const entries = groupRuns(runs);
  const pages = Math.max(1, Math.ceil(entries.length / pageSize));
  page = Math.min(page, pages);
  $("page").textContent = "Page " + page + " of " + pages;
  $("newer").disabled = page <= 1;
  $("older").disabled = page >= pages;
  $("notice").textContent = state.runsUnavailable ?
    (repo?.runs?.length ? "Run updates interrupted. Showing the last known records." :
      "History unavailable. Check that the KFactoryRun CRD is installed, tracking is enabled and this viewer can list and watch runs.") :
    runs.length + (runs.length === 1 ? " run" : " runs") + " · Latest changes first";
  const list = $("runs");
  list.replaceChildren();
  if (!repo) return;
  const base = repo.url;
  $("source").replaceChildren(link(base, repo.name));
  const row = (run, nested) => {
    const pr = base + "/pull/" + run.pullRequest;
    const commit = (sha, label) => /^[0-9a-f]{7,64}$/i.test(sha) ?
      link(base + "/commit/" + sha, label + " " + sha.slice(0, 7)) : null;
    return el("article", "run",
      el("div", "", el("strong", "", link(base + "/issues/" + run.issue,
        issueName(run.issue) + (run.title ? " · " + run.title : ""))),
        run.parent && !nested ? parentLink(base, run) : null,
        runSummary(run),
        el("div", "details mono", run.id, run.round ? " · Round " + run.round : "")),
      el("div", "meta",
        run.pullRequest ? link(pr, "PR #" + run.pullRequest) : null,
        run.pullRequest ? link(pr + "/checks", "Checks") : null,
        run.pullRequest ? link(pr + "/files", "Files") : null,
        commit(run.head, "Head"), commit(run.mergeSHA, "Merge"),
        commit(run.definitionSHA, "Definition")));
  };
  for (const {run, children} of entries.slice((page - 1) * pageSize, page * pageSize)) {
    list.append(row(run));
    if (!children.length) continue;
    const group = el("div", "sub-issues", ...children.map(child => row(child, true)));
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", "Sub-issues of " + issueName(run.issue));
    list.append(group);
  }
  if (!runs.length && !state.runsUnavailable) {
    list.append(empty(q || phase ? "No matching runs." : "No runs recorded for this repository."));
  }
}

function showHistory(show) {
  $("history").hidden = !show;
  $("dashboard").hidden = show;
  $("run-tab").setAttribute("aria-pressed", String(show));
  $("live").setAttribute("aria-pressed", String(!show));
  if (show) renderRuns();
}

$("search").oninput = $("phase").onchange = () => { page = 1; renderRuns(); };
$("older").onclick = () => { page++; renderRuns(); };
$("newer").onclick = () => { page--; renderRuns(); };
$("run-tab").onclick = () => showHistory(true);
$("live").onclick = () => showHistory(false);

function dashboard() {
  const repo = state.repos?.find(r => r.name === filter.value);
  $("views").hidden = !repo;
  if (!$("history").hidden) showHistory(!$("views").hidden);
  const root = $("dashboard");
  if (!repo) {
    root.replaceChildren(el("section", "panel", empty(state.status === "live"
      ? "No repositories found in this namespace." : "Waiting for cluster data…")));
    return;
  }
  const issues = repo.issues || [];
  const byID = new Map((repo.runs || []).map(r => [r.id, r]));
  const current = issues.find(i => i.number === selected) || issues[0];
  selected = current?.number;
  const sidebar = panel("Issues", "issue", issues.length);
  for (const i of issues) {
    const run = byID.get(i.runId);
    const active = i.agents?.filter(a => tone(a.phase) === "running").length || 0;
    const failed = i.agents?.some(a => tone(a.phase) === "failed");
    const button = el("button", "item",
      el("strong", "", issueName(i.number)),
      el("span", "mono", i.pr ? "PR #" + i.pr : ""),
      run ? el("span", runTone(run.phase), phaseText(run.phase)) : el("span", failed ? "failed" : active ? "running" : "idle",
        failed ? "Agent failed" : active ? active + " working" : (i.agents?.length || 0) + " agents"));
    button.setAttribute("aria-pressed", String(current === i));
    button.onclick = () => {
      selected = i.number;
      dashboard();
    };
    sidebar.append(button);
  }
  if (!current) sidebar.append(empty("No active issues."));

  const order = new Map(repo.roles.map((r, index) => [r.role, index]));
  const agents = [...(current?.agents || [])].sort((a, b) =>
    (order.get(a.role) ?? Infinity) - (order.get(b.role) ?? Infinity));
  const workflow = el("section", "panel",
    el("div", "title", el("div", "overline", link(repo.url, repo.name)),
      el("div", "meta", el("h2", "", current
        ? link(current.issueUrl, issueName(current.number)) : "Repository workflow"),
        current?.pr ? link(current.prUrl, "PR #" + current.pr) : null,
        current?.head ? link(current.commitUrl, current.head.slice(0, 7)) : null,
        current?.round ? el("span", "round", "Round " + current.round) : null)));
  const run = byID.get(current?.runId);
  if (run) {
    const title = workflow.querySelector(".title");
    if (run.title) title.append(el("strong", "", run.title));
    if (run.parent) title.append(parentLink(repo.url, run));
    title.append(runSummary(run));
  }
  const flow = el("div", "flow");
  for (const role of repo.roles || []) {
    const agent = agents.find(a => a.role === role.role && (!a.head || !current.head || a.head === current.head));
    const status = tone(agent?.phase);
    flow.append(el("div", "stage " + status,
      el("span", "symbol", icon(status === "done" ? "check" : status === "failed" ? "fail" : role.kind)),
      el("strong", "", role.role),
      el("span", "", agent ? phaseText(agent.phase) : "No agent")));
  }
  if (flow.childElementCount) workflow.append(flow);

  const sessions = panel("Agents", "session", agents.length);
  for (const a of agents) {
    const since = Date.parse(a.since);
    const detail = [a.head && current.head && a.head !== current.head && "Other head " + a.head.slice(0, 7), a.model, a.attempt && "Attempt " + a.attempt,
      Number.isFinite(since) && "Since " + time(since / 1000)].filter(Boolean);
    const row = el("div", "agent",
      el("div", "", el("strong", "", link(a.agentUrl, a.role || a.name)), el("div", "details", detail.join(" · "))),
      el("span", "pill " + tone(a.phase), phaseText(a.phase)),
      a.sessionUrl ? link(a.sessionUrl, "Session") : el("span", "no-session", "—"));
    row.title = a.name;
    sessions.append(row);
  }
  if (!agents.length) sessions.append(empty("Agent details appear here when work starts."));

  const events = (state.events || []).filter(e => e.repo === repo.name);
  if (agents.some(a => a.sessionUrl) || events.some(e => e.sessionUrl)) {
    sessions.append(el("p", "details access", "Sessions require kagent viewer access. Unavailable sessions may show “Not found”."));
  }
  const feed = panel("Repository activity", "activity", events.length);
  const list = el("ol", "events");
  for (const e of events) {
    list.append(el("li", "event",
      el("time", "mono", time(e.at)),
      el("span", "dot " + tone(e.phase)),
      el("div", "", el("strong", "", [e.issue && "#" + e.issue, e.role].filter(Boolean).join(" · ")),
        " ", e.message),
      e.sessionUrl ? link(e.sessionUrl, "Session") : null));
  }
  feed.append(events.length ? list : empty("Waiting for agent changes in this repository."));

  // Keep the list position and keyboard focus across snapshots.
  const scroll = root.querySelector(".events")?.scrollTop || 0;
  const focus = document.activeElement;
  const old = [...root.querySelectorAll("button,a")];
  const index = old.indexOf(focus);
  root.replaceChildren(sidebar, el("div", "content", workflow, sessions, feed));
  list.scrollTop = scroll;
  if (index >= 0) {
    const next = [...root.querySelectorAll("button,a")];
    const matches = n => n && n.href === focus.href && n.firstChild.textContent === focus.firstChild.textContent;
    (matches(next[index]) ? next[index] : next.find(matches))?.focus({ preventScroll: true });
  }
}

function status(label, cls, message) {
  $("connection").className = "pill " + cls;
  $("connection").textContent = label;
  $("warning").hidden = !message;
  $("warning").textContent = message || "";
}

filter.onchange = () => {
  selected = undefined;
  page = 1;
  dashboard();
};

const stream = new EventSource("/events");
stream.onerror = () => status("Reconnecting", "waiting", "Connection lost. Displayed data may be out of date.");
stream.onmessage = event => {
  const snapshot = JSON.parse(event.data);
  if (snapshot.status === "live") status("Live", "running");
  else if (snapshot.status === "stale") status("Stale", "failed", "Cluster unavailable. Check your context and read permissions. Retrying…");
  else status("Connecting", "waiting");
  $("context").textContent = [snapshot.context, snapshot.namespace].filter(Boolean).join(" / ");
  $("updated").textContent = snapshot.at ? "Last update " + time(snapshot.at) : "";
  const repos = (snapshot.repos || []).map(r => r.name);
  if (JSON.stringify(repos) !== JSON.stringify([...filter.options].map(o => o.value))) {
    const previous = filter.value;
    filter.replaceChildren(...repos.map(name => new Option(name, name)));
    if (repos.includes(previous)) filter.value = previous;
    else selected = undefined;
    filter.hidden = repos.length < 2;
  }
  const changed = !state || state.status !== snapshot.status || state.runsUnavailable !== snapshot.runsUnavailable ||
    JSON.stringify([state.repos, state.events]) !== JSON.stringify([snapshot.repos, snapshot.events]);
  state = snapshot;
  if (changed) dashboard();
};
