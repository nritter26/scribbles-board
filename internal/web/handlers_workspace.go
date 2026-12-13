package web

import (
	"bytes"
	"encoding/json"
	"net/http"

	"scribbles/internal/store"
)

// BenchmarkPreset is a ready-to-run workload shown in the workspace.
type BenchmarkPreset struct {
	Name        string
	Description string
	Type        string
	Target      string
	Config      string
}

// WorkspaceConfig is one recent job with its config pretty-printed for
// inspection.
type WorkspaceConfig struct {
	Run    store.JobRow
	Config string
}

// WorkspaceView is the developer workspace payload.
type WorkspaceView struct {
	Projects  []store.Project
	Runs      []store.JobRow
	Configs   []WorkspaceConfig
	Templates []store.JobTemplate
	Models    []store.Model
	Datasets  []store.Dataset
	Presets   []BenchmarkPreset
	Jupyter   string
	AIEnabled bool
}

// workspacePresets are the standard workloads of this cluster. They submit
// through the same POST /jobs route as the manual form.
func workspacePresets() []BenchmarkPreset {
	return []BenchmarkPreset{
		{Name: "Smoke test", Description: "Fake workload, 10 steps on any pull worker.", Type: "fake",
			Target: "worker", Config: `{"type":"fake","steps":10,"delay_s":0.05}`},
		{Name: "MNIST CPU", Description: "NumPy MLP, 2 epochs on a CPU pull worker.", Type: "mnist_mlp",
			Target: "worker", Config: `{"type":"mnist_mlp","epochs":2,"batch_size":64,"hidden_size":128}`},
		{Name: "MNIST CUDA", Description: "PyTorch MLP on a CUDA worker with 2 GB VRAM.", Type: "mnist_mlp",
			Target: "worker", Config: `{"type":"mnist_mlp","epochs":2,"batch_size":256,"hidden_size":256}`},
		{Name: "GPU demo", Description: "Kubernetes push path, short GPU benchmark.", Type: "gpu_demo",
			Target: "kubernetes", Config: `{"type":"gpu_demo","epochs":1,"batch_size":256,"steps_per_epoch":100}`},
	}
}

// prettyConfig indents a stored JSON config, falling back to the raw text.
func prettyConfig(raw string) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}

// handleWorkspace renders the developer workspace: projects, inspectable job
// configs, benchmark presets, artifacts and the external Jupyter link.
func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	projects, _ := s.store.ListProjects(ctx, false)
	runs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 25})
	templates, _ := s.store.ListJobTemplates(ctx)
	models, _ := s.store.ListModels(ctx)
	datasets, _ := s.store.ListDatasets(ctx)

	view := WorkspaceView{
		Projects: projects, Runs: runs, Templates: templates, Models: models,
		Datasets: datasets, Presets: workspacePresets(), Jupyter: s.cfg.JupyterURL,
		AIEnabled: s.cfg.AI(),
	}
	for _, row := range runs {
		view.Configs = append(view.Configs, WorkspaceConfig{Run: row, Config: prettyConfig(row.Job.Config)})
	}
	s.render(w, r, "workspace", "Workspace", view)
}
