package web

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/joelhelbling/kkullm/api"
	"github.com/joelhelbling/kkullm/model"
	"github.com/joelhelbling/kkullm/store"
)

type adminProjectRow struct {
	ID          int
	Name        string
	Description string
	CardCount   int
	AgentCount  int
	AssetCount  int
	Agents      []model.Agent
	Assets      []model.ProjectAsset

	// Open marks the row as expanded on render; Tab names the selected tab
	// ("agents", "assets", or "settings").
	Open bool
	Tab  string

	// EditName / EditDescription prefill the Settings tab form. They equal
	// Name / Description except on an error re-render, where they carry the
	// values the user submitted.
	EditName        string
	EditDescription string
}

// adminProjectForm carries the values a user submitted, so an error
// re-render can repopulate the reopened modal.
type adminProjectForm struct {
	ID          int
	Name        string
	Description string
}

// adminAgentForm carries submitted values for an error re-render.
type adminAgentForm struct {
	ID      int
	Name    string
	Project string
	Bio     string
}

// adminAssetForm carries submitted values for an error re-render.
type adminAssetForm struct {
	ID          int
	Name        string
	Project     string
	Description string
	URL         string
}

// adminProjectsData is the model for the Projects admin page, which also
// hosts each project's agents and assets.
type adminProjectsData struct {
	Section   string
	Projects  []adminProjectRow
	Error     string
	Form      adminProjectForm
	AgentForm adminAgentForm
	AssetForm adminAssetForm
	// Reopen names the modal to reopen after an error: "", "project-create",
	// "agent-create", "agent-edit", "asset-create", or "asset-edit".
	// Project edits happen inline in the Settings tab, so they have no modal.
	Reopen string
}

type adminDangerData struct {
	Section string
}

const purgePhrase = "PURGE DATABASE"

// Tabs inside an expanded project row.
const (
	tabAgents   = "agents"
	tabAssets   = "assets"
	tabSettings = "settings"
)

func validTab(tab string) bool {
	return tab == tabAgents || tab == tabAssets || tab == tabSettings
}

// projectsURL builds the Projects page URL with one project expanded on the
// given tab, so a POST-redirect lands the user back where they were working.
func projectsURL(projectID int, tab string) string {
	v := url.Values{}
	v.Set("open", strconv.Itoa(projectID))
	if tab != "" {
		v.Set("tab", tab)
	}
	return "/admin/projects?" + v.Encode()
}

func (ws *WebServer) handleAdminRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/projects", http.StatusSeeOther)
}

// handleAdminLegacySection redirects the old standalone Agents and Assets
// pages to Projects, where agents and assets now live.
func (ws *WebServer) handleAdminLegacySection(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/projects", http.StatusSeeOther)
}

func (ws *WebServer) handleAdminProjects(w http.ResponseWriter, r *http.Request) {
	data, err := ws.projectsPageData()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// ?open=3,5 expands those projects; ?tab= selects their tab.
	tab := r.URL.Query().Get("tab")
	if !validTab(tab) {
		tab = tabAgents
	}
	open := map[int]bool{}
	for _, part := range strings.Split(r.URL.Query().Get("open"), ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			open[id] = true
		}
	}
	for i := range data.Projects {
		if open[data.Projects[i].ID] {
			data.Projects[i].Open = true
			data.Projects[i].Tab = tab
		}
	}
	ws.renderProjectsPage(w, http.StatusOK, data)
}

// projectsPageData builds the full Projects admin page model from the store,
// including every project's agents and assets.
func (ws *WebServer) projectsPageData() (adminProjectsData, error) {
	projects, err := ws.store.ListProjects()
	if err != nil {
		return adminProjectsData{}, err
	}
	agents, err := ws.store.ListAgents("")
	if err != nil {
		return adminProjectsData{}, err
	}
	assets, err := ws.store.ListAssets(store.AssetListParams{})
	if err != nil {
		return adminProjectsData{}, err
	}
	agentsBy := map[int][]model.Agent{}
	for _, a := range agents {
		agentsBy[a.ProjectID] = append(agentsBy[a.ProjectID], a)
	}
	assetsBy := map[int][]model.ProjectAsset{}
	for _, a := range assets {
		assetsBy[a.ProjectID] = append(assetsBy[a.ProjectID], a)
	}

	rows := make([]adminProjectRow, 0, len(projects))
	for _, p := range projects {
		cc, err := ws.store.CountCardsForProject(p.ID)
		if err != nil {
			return adminProjectsData{}, err
		}
		rows = append(rows, adminProjectRow{
			ID: p.ID, Name: p.Name, Description: p.Description,
			CardCount: cc, AgentCount: len(agentsBy[p.ID]), AssetCount: len(assetsBy[p.ID]),
			Agents: agentsBy[p.ID], Assets: assetsBy[p.ID],
			Tab:      tabAgents,
			EditName: p.Name, EditDescription: p.Description,
		})
	}
	return adminProjectsData{Section: "projects", Projects: rows}, nil
}

func (ws *WebServer) renderProjectsPage(w http.ResponseWriter, status int, data adminProjectsData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := tmpl.ExecuteTemplate(w, "admin_projects", data); err != nil {
		// Headers are already sent; nothing more we can do but log via the error.
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// renderAdminError re-renders the Projects page with an error banner. The
// setup func fills in the submitted form values and which row/modal to reopen.
func (ws *WebServer) renderAdminError(w http.ResponseWriter, msg string, setup func(*adminProjectsData)) {
	data, err := ws.projectsPageData()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data.Error = msg
	setup(&data)
	ws.renderProjectsPage(w, http.StatusBadRequest, data)
}

// openRow expands the first row matching match on the given tab and returns it.
func openRow(data *adminProjectsData, tab string, match func(adminProjectRow) bool) *adminProjectRow {
	for i := range data.Projects {
		if match(data.Projects[i]) {
			data.Projects[i].Open = true
			data.Projects[i].Tab = tab
			return &data.Projects[i]
		}
	}
	return nil
}

func byProjectName(name string) func(adminProjectRow) bool {
	return func(r adminProjectRow) bool { return r.Name == name }
}

func byProjectID(id int) func(adminProjectRow) bool {
	return func(r adminProjectRow) bool { return r.ID == id }
}

func (ws *WebServer) renderProjectCreateError(w http.ResponseWriter, msg string, form adminProjectForm) {
	ws.renderAdminError(w, msg, func(d *adminProjectsData) {
		d.Form = form
		d.Reopen = "project-create"
	})
}

func (ws *WebServer) renderProjectEditError(w http.ResponseWriter, msg string, form adminProjectForm) {
	ws.renderAdminError(w, msg, func(d *adminProjectsData) {
		d.Form = form
		if row := openRow(d, tabSettings, byProjectID(form.ID)); row != nil {
			row.EditName = form.Name
			row.EditDescription = form.Description
		}
	})
}

func (ws *WebServer) renderAgentError(w http.ResponseWriter, msg string, form adminAgentForm, reopen string) {
	ws.renderAdminError(w, msg, func(d *adminProjectsData) {
		d.AgentForm = form
		d.Reopen = "agent-" + reopen
		openRow(d, tabAgents, byProjectName(form.Project))
	})
}

func (ws *WebServer) renderAssetError(w http.ResponseWriter, msg string, form adminAssetForm, reopen string) {
	ws.renderAdminError(w, msg, func(d *adminProjectsData) {
		d.AssetForm = form
		d.Reopen = "asset-" + reopen
		openRow(d, tabAssets, byProjectName(form.Project))
	})
}

func (ws *WebServer) handleAdminCreateAgent(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	projectName := strings.TrimSpace(r.FormValue("project"))
	bio := strings.TrimSpace(r.FormValue("bio"))
	form := adminAgentForm{Name: name, Project: projectName, Bio: bio}

	if name == "" {
		ws.renderAgentError(w, "Agent name is required.", form, "create")
		return
	}
	if projectName == "" {
		ws.renderAgentError(w, "Please choose a project for the agent.", form, "create")
		return
	}
	project, err := ws.store.GetProjectByName(projectName)
	if err != nil {
		ws.renderAgentError(w, fmt.Sprintf("Project %q was not found.", projectName), form, "create")
		return
	}
	if _, err := ws.store.CreateAgent(name, project.ID, bio); err != nil {
		if isUniqueViolation(err) {
			ws.renderAgentError(w, fmt.Sprintf("An agent named %q already exists.", name), form, "create")
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, projectsURL(project.ID, tabAgents), http.StatusSeeOther)
}

func (ws *WebServer) handleAdminUpdateAgent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	bio := strings.TrimSpace(r.FormValue("bio"))
	form := adminAgentForm{ID: id, Name: name, Bio: bio}
	// The agent's project is fixed; look it up so an error re-render can
	// reopen the right row and show it read-only in the edit modal.
	back := "/admin/projects"
	if agent, err := ws.store.GetAgent(id); err == nil {
		form.Project = agent.Project
		back = projectsURL(agent.ProjectID, tabAgents)
	}

	if name == "" {
		ws.renderAgentError(w, "Agent name is required.", form, "edit")
		return
	}
	if err := ws.store.UpdateAgent(id, name, bio); err != nil {
		if isUniqueViolation(err) {
			ws.renderAgentError(w, fmt.Sprintf("An agent named %q already exists.", name), form, "edit")
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ws.broadcastAgentRenamed(id, name)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (ws *WebServer) handleAdminCreateProject(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	description := strings.TrimSpace(r.FormValue("description"))
	form := adminProjectForm{Name: name, Description: description}

	if name == "" {
		ws.renderProjectCreateError(w, "Project name is required.", form)
		return
	}
	p, err := ws.store.CreateProject(name, description)
	if err != nil {
		if isUniqueViolation(err) {
			ws.renderProjectCreateError(w, fmt.Sprintf("A project named %q already exists.", name), form)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, projectsURL(p.ID, tabAgents), http.StatusSeeOther)
}

func (ws *WebServer) handleAdminUpdateProject(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	description := strings.TrimSpace(r.FormValue("description"))
	form := adminProjectForm{ID: id, Name: name, Description: description}

	if name == "" {
		ws.renderProjectEditError(w, "Project name is required.", form)
		return
	}
	if err := ws.store.UpdateProject(id, name, description); err != nil {
		if isUniqueViolation(err) {
			ws.renderProjectEditError(w, fmt.Sprintf("A project named %q already exists.", name), form)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ws.broadcastProjectRenamed(id, name)
	http.Redirect(w, r, projectsURL(id, tabSettings), http.StatusSeeOther)
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
// The modernc.org/sqlite driver reports these with the text
// "UNIQUE constraint failed" in the error message.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func (ws *WebServer) handleAdminDeleteProject(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	p, err := ws.store.GetProject(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Stale id — recover by redirecting back to list.
			http.Redirect(w, r, "/admin/projects", http.StatusSeeOther)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.FormValue("confirm") != p.Name {
		http.Error(w, "confirmation does not match project name", http.StatusBadRequest)
		return
	}
	if err := ws.store.DeleteProject(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ws.broadcastProjectDeleted(id)
	http.Redirect(w, r, "/admin/projects", http.StatusSeeOther)
}

func (ws *WebServer) handleAdminDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	back := "/admin/projects"
	if agent, err := ws.store.GetAgent(id); err == nil {
		back = projectsURL(agent.ProjectID, tabAgents)
	}
	if err := ws.store.DeleteAgent(id); err != nil {
		// Stale id (not found) is an idempotent recovery.
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "not found") {
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ws.broadcastAgentDeleted(id)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (ws *WebServer) handleAdminCreateAsset(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	projectName := strings.TrimSpace(r.FormValue("project"))
	description := strings.TrimSpace(r.FormValue("description"))
	assetURL := strings.TrimSpace(r.FormValue("url"))
	form := adminAssetForm{Name: name, Project: projectName, Description: description, URL: assetURL}

	if name == "" {
		ws.renderAssetError(w, "Asset name is required.", form, "create")
		return
	}
	if projectName == "" {
		ws.renderAssetError(w, "Please choose a project for the asset.", form, "create")
		return
	}
	project, err := ws.store.GetProjectByName(projectName)
	if err != nil {
		ws.renderAssetError(w, fmt.Sprintf("Project %q was not found.", projectName), form, "create")
		return
	}
	if _, err := ws.store.CreateAsset(project.ID, name, description, assetURL); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, projectsURL(project.ID, tabAssets), http.StatusSeeOther)
}

func (ws *WebServer) handleAdminUpdateAsset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	description := strings.TrimSpace(r.FormValue("description"))
	assetURL := strings.TrimSpace(r.FormValue("url"))
	form := adminAssetForm{ID: id, Name: name, Description: description, URL: assetURL}
	// The asset's project is fixed; look it up so an error re-render can
	// reopen the right row and show it read-only in the edit modal.
	back := "/admin/projects"
	if asset, err := ws.store.GetAsset(id); err == nil {
		form.Project = asset.Project
		back = projectsURL(asset.ProjectID, tabAssets)
	}

	if name == "" {
		ws.renderAssetError(w, "Asset name is required.", form, "edit")
		return
	}
	if err := ws.store.UpdateAsset(id, name, description, assetURL); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (ws *WebServer) handleAdminDeleteAsset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	back := "/admin/projects"
	if asset, err := ws.store.GetAsset(id); err == nil {
		back = projectsURL(asset.ProjectID, tabAssets)
	}
	if err := ws.store.DeleteAsset(id); err != nil {
		// Stale id (not found) is an idempotent recovery.
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "not found") {
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (ws *WebServer) handleAdminDanger(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, "admin_danger", adminDangerData{Section: "danger"}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (ws *WebServer) handleAdminPurge(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.FormValue("confirm") != purgePhrase {
		http.Error(w, "confirmation phrase does not match", http.StatusBadRequest)
		return
	}
	if err := ws.store.Purge(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ws.broadcastDatasetReset()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (ws *WebServer) broadcastDatasetReset() {
	ws.events.Publish(api.Event{Type: "dataset_reset"})
}

func (ws *WebServer) broadcastProjectRenamed(id int, name string) {
	ws.events.Publish(api.Event{Type: "project_renamed", Data: map[string]any{"id": id, "name": name}})
}

func (ws *WebServer) broadcastProjectDeleted(id int) {
	ws.events.Publish(api.Event{Type: "project_deleted", Data: map[string]int{"id": id}})
}

func (ws *WebServer) broadcastAgentRenamed(id int, name string) {
	ws.events.Publish(api.Event{Type: "agent_renamed", Data: map[string]any{"id": id, "name": name}})
}

func (ws *WebServer) broadcastAgentDeleted(id int) {
	ws.events.Publish(api.Event{Type: "agent_deleted", Data: map[string]int{"id": id}})
}
