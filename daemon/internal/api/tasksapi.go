package api

import (
	"context"
	"errors"
	"log"
	"net/http"

	"blockhost/daemon/internal/tasks"
)

func taskErr(w http.ResponseWriter, err error) {
	var ve *tasks.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, tasks.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, tasks.ErrRunning):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, err)
	}
}

func (a *API) listTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Tasks.List())
}

func (a *API) getTask(w http.ResponseWriter, r *http.Request) {
	v, err := a.Tasks.Get(r.PathValue("id"))
	if err != nil {
		taskErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) createTask(w http.ResponseWriter, r *http.Request) {
	var t tasks.Task
	if !decode(w, r, &t) {
		return
	}
	v, err := a.Tasks.Create(t)
	if err != nil {
		taskErr(w, err)
		return
	}
	log.Printf("task %q created by %s", v.Name, clientIP(r))
	writeJSON(w, http.StatusCreated, v)
}

func (a *API) updateTask(w http.ResponseWriter, r *http.Request) {
	var t tasks.Task
	if !decode(w, r, &t) {
		return
	}
	v, err := a.Tasks.Update(r.PathValue("id"), t)
	if err != nil {
		taskErr(w, err)
		return
	}
	log.Printf("task %q changed by %s", v.Name, clientIP(r))
	writeJSON(w, http.StatusOK, v)
}

func (a *API) deleteTask(w http.ResponseWriter, r *http.Request) {
	if err := a.Tasks.Delete(r.PathValue("id")); err != nil {
		taskErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) runTask(w http.ResponseWriter, r *http.Request) {
	v, err := a.Tasks.RunNow(context.Background(), r.PathValue("id"))
	if err != nil {
		taskErr(w, err)
		return
	}
	log.Printf("task %q run by %s", v.Name, clientIP(r))
	writeJSON(w, http.StatusOK, v)
}

func (a *API) stopTask(w http.ResponseWriter, r *http.Request) {
	if err := a.Tasks.Stop(r.PathValue("id")); err != nil {
		taskErr(w, err)
		return
	}
	a.getTask(w, r)
}
