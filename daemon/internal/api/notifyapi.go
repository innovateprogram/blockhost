package api

import (
	"errors"
	"log"
	"net/http"

	"blockhost/daemon/internal/notify"
	"blockhost/daemon/internal/system"
)

func (a *API) getNotify(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Notify.Status())
}

func writeNotifyErr(w http.ResponseWriter, err error, code int) {
	var ve *notify.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, ve.Msg)
		return
	}
	writeError(w, code, err.Error())
}

func (a *API) setNotify(w http.ResponseWriter, r *http.Request) {
	var c notify.Change
	if !decode(w, r, &c) {
		return
	}
	st, err := a.Notify.Set(c)
	if err != nil {
		writeNotifyErr(w, err, http.StatusInternalServerError)
		return
	}
	log.Printf("alerts changed by %s", clientIP(r))
	writeJSON(w, http.StatusOK, st)
}

func (a *API) testNotify(w http.ResponseWriter, r *http.Request) {
	st, err := a.Notify.Test(r.Context(), system.Hostname())
	if err != nil {
		writeNotifyErr(w, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
