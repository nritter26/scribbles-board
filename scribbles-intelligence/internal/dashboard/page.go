package dashboard

const page = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="60">
<title>Scribbles Intelligence</title>
<style>
  :root { color-scheme: dark; --bg:#0b1020; --panel:#141a2e; --panel2:#1b2340; --text:#e8ecff; --muted:#93a0c8; --line:#2a3454; --accent:#7aa2ff; --good:#43d19e; --bad:#ff6b81; --warn:#ffc857; }
  * { box-sizing: border-box; }
  body { margin:0; background:linear-gradient(180deg,#0b1020,#0d1428 40%,#0b1020); color:var(--text); font:14px/1.5 ui-sans-serif,system-ui,-apple-system,Segoe UI,Roboto,sans-serif; }
  main { max-width:1180px; margin:0 auto; padding:28px 20px 60px; }
  header { display:flex; align-items:baseline; justify-content:space-between; gap:16px; flex-wrap:wrap; margin-bottom:22px; }
  h1 { margin:0; font-size:26px; letter-spacing:-.02em; }
  h1 span { color:var(--accent); }
  h2 { font-size:15px; text-transform:uppercase; letter-spacing:.08em; color:var(--muted); margin:30px 0 10px; }
  .sub { color:var(--muted); font-size:12px; }
  .grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(160px,1fr)); gap:12px; }
  .card { background:var(--panel); border:1px solid var(--line); border-radius:12px; padding:14px 16px; }
  .card .label { color:var(--muted); font-size:11px; text-transform:uppercase; letter-spacing:.08em; }
  .card .value { font-size:24px; font-weight:650; margin-top:4px; font-variant-numeric:tabular-nums; }
  .card .value small { font-size:12px; color:var(--muted); font-weight:400; }
  .panel { background:var(--panel); border:1px solid var(--line); border-radius:12px; overflow:hidden; }
  table { width:100%; border-collapse:collapse; }
  th, td { text-align:left; padding:10px 12px; border-bottom:1px solid var(--line); vertical-align:top; }
  th { color:var(--muted); font-size:11px; text-transform:uppercase; letter-spacing:.07em; font-weight:600; background:var(--panel2); }
  tr:last-child td { border-bottom:0; }
  td.num { font-variant-numeric:tabular-nums; white-space:nowrap; }
  .status { display:inline-block; padding:2px 7px; border-radius:999px; font-size:11px; border:1px solid var(--line); color:var(--muted); }
  .status.succeeded, .status.online { color:var(--good); border-color:rgba(67,209,158,.35); background:rgba(67,209,158,.08); }
  .status.failed { color:var(--bad); border-color:rgba(255,107,129,.35); background:rgba(255,107,129,.08); }
  .status.running, .status.submitting { color:var(--accent); border-color:rgba(122,162,255,.35); background:rgba(122,162,255,.08); }
  .charts { display:grid; grid-template-columns:repeat(auto-fit,minmax(320px,1fr)); gap:12px; }
  .chart { padding:14px 16px; }
  .chart .head { display:flex; justify-content:space-between; gap:10px; color:var(--muted); font-size:12px; margin-bottom:8px; }
  .chart .head strong { color:var(--text); font-weight:600; }
  .chart-svg { width:100%; height:132px; display:block; }
  .chart-svg .grid { stroke:var(--line); stroke-width:1; stroke-dasharray:2 4; }
  .chart-svg .axis { fill:var(--muted); font-size:9px; font-variant-numeric:tabular-nums; }
  .legend { display:flex; flex-wrap:wrap; gap:6px 16px; margin-top:8px; font-size:12px; color:var(--muted); }
  .legend i { display:inline-block; width:8px; height:8px; border-radius:2px; margin-right:5px; }
  .legend b { color:var(--text); font-weight:600; font-variant-numeric:tabular-nums; }
  .bar { height:5px; background:var(--panel2); border-radius:999px; overflow:hidden; margin-top:5px; min-width:70px; }
  .bar span { display:block; height:100%; background:var(--accent); border-radius:999px; }
  .warn { background:rgba(255,200,87,.08); border:1px solid rgba(255,200,87,.3); color:var(--warn); padding:10px 14px; border-radius:10px; margin-bottom:16px; }
  .warn ul { margin:0; padding-left:18px; }
  .muted { color:var(--muted); }
  .empty { padding:22px 16px; color:var(--muted); }
  a { color:var(--accent); }
  footer { margin-top:36px; color:var(--muted); font-size:12px; display:flex; justify-content:space-between; gap:16px; flex-wrap:wrap; }
  @media (max-width:560px) { th:nth-child(5), td:nth-child(5) { display:none; } main { padding:20px 12px 40px; } }
</style>
</head>
<body>
<main>
<header>
  <div><h1>Scribbles <span>Intelligence</span></h1><div class="sub">Training runs, experiment metrics and worker capacity · refreshes every 60s</div></div>
  <div class="sub">Snapshot {{.Now.Local.Format "02 Jan 2006 15:04:05"}}</div>
</header>

{{if .Warnings}}<div class="warn"><ul>{{range .Warnings}}<li>{{.}}</li>{{end}}</ul></div>{{end}}

<section class="grid">
  <div class="card"><div class="label">Cluster CPU</div><div class="value">{{if .Cluster.HasCPU}}{{pct .Cluster.CPUPercent}}{{else}}—{{end}}</div></div>
  <div class="card"><div class="label">Memory pressure</div><div class="value">{{if .Cluster.HasMemory}}{{pct .Cluster.MemoryPercent}}{{else}}—{{end}}</div></div>
  <div class="card"><div class="label">Disk used</div><div class="value">{{if .Cluster.HasDisk}}{{pct .Cluster.DiskUsedPercent}}{{else}}—{{end}}</div></div>
  <div class="card"><div class="label">Workers online</div><div class="value">{{workersOnline .Workers}} <small>/ {{len .Workers}}</small></div></div>
  <div class="card"><div class="label">Recent runs</div><div class="value">{{len .Runs}}</div></div>
</section>

<h2>Training curves · MLflow{{if .ChartRunName}} · charting {{.ChartRunName}}{{end}}</h2>
{{if .Charts}}
<div class="charts">
{{range .Charts}}
  <div class="panel chart">
    <div class="head"><strong>{{.Title}}</strong><span>{{.Steps}}</span></div>
    {{chartSVG .}}
    <div class="legend">{{range .Series}}<span><i style="background:{{.Color}}"></i>{{.Key}} · last <b>{{.Last}}</b> <span class="muted">min {{.Min}} · max {{.Max}}</span></span>{{end}}</div>
  </div>
{{end}}
</div>
{{else if .ChartRun}}<div class="panel empty">MLflow returned no metric history for this run.</div>
{{else}}<div class="panel empty">No MLflow run was available for charting.</div>{{end}}

<h2>Experiment runs · MLflow</h2>
<div class="panel">
{{if .Runs}}<table>
<thead><tr><th>Run</th><th>Status</th><th>Loss</th><th>Accuracy</th><th>Started</th><th></th></tr></thead>
<tbody>{{range .Runs}}<tr>
  <td><strong>{{if .Name}}{{.Name}}{{else}}{{.ID}}{{end}}</strong><div class="sub">{{paramSummary .Params}}</div></td>
  <td><span class="status {{lower .Status}}">{{.Status}}</span></td>
  <td class="num">{{lossValue .}}</td>
  <td class="num">{{accValue .}}</td>
  <td class="num muted">{{short .StartTime}}</td>
  <td class="num">{{if eq .ID $.ChartRun}}<span class="muted">charting</span>{{else}}<a href="/dashboard?run={{.ID}}">chart</a>{{end}}</td>
</tr>{{end}}</tbody>
</table>{{else}}<div class="empty">MLflow returned no runs.</div>{{end}}
</div>

<h2>Worker load · Prometheus</h2>
<div class="panel">
{{if .WorkerLoad}}<table>
<thead><tr><th>Worker</th><th>Type</th><th>CPU</th><th>Memory</th><th>Pods</th><th>GPUs</th></tr></thead>
<tbody>{{range .WorkerLoad}}<tr>
  <td><strong>{{.Worker}}</strong></td>
  <td class="muted">{{if .Type}}{{.Type}}{{else}}—{{end}}</td>
  <td>{{if .HasCPU}}<div class="num">{{pct .CPUPercent}}</div>{{bar .CPUPercent}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td>{{if .HasMemory}}<div class="num">{{pct .MemoryPercent}}</div>{{bar .MemoryPercent}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td class="num">{{if .HasPods}}{{.Pods}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td class="num">{{if .HasGPUs}}{{.GPUs}}{{else}}<span class="muted">—</span>{{end}}</td>
</tr>{{end}}</tbody>
</table>{{else}}<div class="empty">Prometheus returned no worker metrics.</div>{{end}}
</div>

{{if .GPUs}}
<h2>GPU exporters · Prometheus</h2>
<div class="panel">
<table>
<thead><tr><th>Exporter</th><th>Utilisation</th><th>VRAM used</th><th>Temperature</th></tr></thead>
<tbody>{{range .GPUs}}<tr>
  <td><strong>{{.Name}}</strong></td>
  <td>{{if .HasUtil}}<div class="num">{{pct .UtilPercent}}</div>{{bar .UtilPercent}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td>{{if .HasVRAM}}<div class="num">{{pct .VRAMPercent}}</div>{{bar .VRAMPercent}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td class="num">{{if .HasTemp}}{{num .TempC}} °C{{else}}<span class="muted">—</span>{{end}}</td>
</tr>{{end}}</tbody>
</table>
</div>
{{end}}

<h2>Worker capacity · Scribbles</h2>
<div class="panel">
{{if .Workers}}<table>
<thead><tr><th>Worker</th><th>Status</th><th>Slots</th><th>GPU</th><th>Free VRAM</th><th>Free RAM</th><th>Last seen</th></tr></thead>
<tbody>{{range .Workers}}<tr>
  <td><strong>{{.ID}}</strong><div class="sub">{{.Platform}}{{if .Runtime}} · {{.Runtime}}{{end}}</div></td>
  <td><span class="status {{lower .Status}}">{{if .Online}}online{{else}}{{if .Status}}{{.Status}}{{else}}offline{{end}}{{end}}</span></td>
  <td class="num">{{if .Slots}}{{.Slots}}{{else}}—{{end}}</td>
  <td>{{if .GPU}}{{.GPU}}{{else}}<span class="muted">—</span>{{end}}{{if .GPUMemoryMB}}<div class="sub">{{mb .GPUMemoryMB}}</div>{{end}}</td>
  <td class="num">{{if .FreeVRAMMB}}{{mb .FreeVRAMMB}}{{else}}—{{end}}</td>
  <td class="num">{{if .FreeRAMMB}}{{mb .FreeRAMMB}}{{else}}—{{end}}</td>
  <td class="num muted">{{short .LastSeen}}</td>
</tr>{{end}}</tbody>
</table>{{else}}<div class="empty">The scheduler returned no workers.</div>{{end}}
</div>

<h2>Recent jobs · Scribbles</h2>
<div class="panel">
{{if .Jobs}}<table>
<thead><tr><th>Job</th><th>Status</th><th>Hardware</th><th>Worker</th><th>Created</th></tr></thead>
<tbody>{{range .Jobs}}<tr>
  <td><strong>#{{.ID}}</strong> {{.Type}}<div class="sub">{{if .Error}}{{.Error}}{{else}}{{.Title}}{{end}}</div></td>
  <td><span class="status {{lower .Status}}">{{.Status}}</span></td>
  <td>{{if .Hardware}}{{.Hardware}}{{else}}<span class="muted">—</span>{{end}}</td>
  <td>{{if .WorkerID}}{{.WorkerID}}{{else}}<span class="muted">unassigned</span>{{end}}</td>
  <td class="num muted">{{short .CreatedAt}}</td>
</tr>{{end}}</tbody>
</table>{{else}}<div class="empty">No recent jobs.</div>{{end}}
</div>

<footer>
  <span>Read-only view. Reports are generated by the scheduler and delivered to Telegram.</span>
  <span><a href="/healthz">health</a> · <a href="/metrics">metrics</a></span>
</footer>
</main>
</body>
</html>`
