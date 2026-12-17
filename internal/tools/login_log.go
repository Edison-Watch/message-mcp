package tools

import (
	"errors"

	"github.com/rs/zerolog"
)

// logError writes a failure the sign-in page reports to the user to the
// server log, with its cause, which the page doesn't show.
func (ls *loginSession) logError(what string, err error) {
	log := zerolog.Nop()
	if ls.net != nil && ls.net.Bridge != nil {
		log = ls.net.Bridge.Log
	}
	log.Warn().Err(err).Str("component", "sign-in page").Msg(what)
}

// logFailure logs a step that failed, unless the sign-in was being shut
// down (that is no failure) or another request moved it on first. values are
// what the user or agent submitted: a connector error may quote them, so they
// never reach the log.
func (ls *loginSession) logFailure(what string, err error, values map[string]string) {
	if err == nil || errors.Is(err, errStepChanged) || ls.ctx.Err() != nil {
		return
	}
	if len(values) > 0 {
		msg := redactValues(err.Error(), values)
		for _, v := range values {
			if echoes(msg, v) {
				msg = "the error quoted a submitted value"
				break
			}
		}
		err = errors.New(msg)
	}
	ls.logError(what, err)
}
