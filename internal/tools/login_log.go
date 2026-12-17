package tools

import "github.com/rs/zerolog"

// logError writes a failure the sign-in page reports to the user to the
// server log, with its cause, which the page doesn't show.
func (ls *loginSession) logError(what string, err error) {
	log := zerolog.Nop()
	if ls.net != nil && ls.net.Bridge != nil {
		log = ls.net.Bridge.Log
	}
	log.Warn().Err(err).Str("component", "sign-in page").Msg(what)
}
