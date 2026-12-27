package api

import (
	"net/http"

	"marmot/internal/store"
)

// handlerFunc is an authenticated handler.
type handlerFunc func(w http.ResponseWriter, r *http.Request, a *authCtx)

// routes wires every endpoint of openapi.yaml with the least role it needs.
// Reading is open to every role; changing the node needs operator;
// managing administrators needs owner.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.consoleRoutes(mux)
	public := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, h) }
	authed := func(pattern string, min store.Role, h handlerFunc) {
		mux.Handle(pattern, s.authenticate(min, false, h))
	}
	// setupAllowed permits access while MustChangePassword or RequireTOTP is active.
	setupAllowed := func(pattern string, min store.Role, h handlerFunc) {
		mux.Handle(pattern, s.authenticate(min, true, h))
	}
	const v1 = "/api/v1"

	public("GET /healthz", s.handleHealthz)
	public("GET /readyz", s.handleReadyz)
	public("GET "+v1+"/healthz", s.handleHealthz)
	public("GET "+v1+"/readyz", s.handleReadyz)
	public("POST "+v1+"/auth/login", s.handleLogin)

	setupAllowed("POST "+v1+"/auth/logout", store.RoleViewer, s.handleLogout)
	setupAllowed("GET "+v1+"/auth/me", store.RoleViewer, s.handleMe)
	setupAllowed("PUT "+v1+"/auth/password", store.RoleViewer, s.handlePasswordChange)
	setupAllowed("POST "+v1+"/auth/totp", store.RoleViewer, s.handleTOTPStart)
	setupAllowed("PUT "+v1+"/auth/totp", store.RoleViewer, s.handleTOTPConfirm)
	authed("DELETE "+v1+"/auth/totp", store.RoleViewer, s.handleTOTPDisable)

	for _, method := range []string{"GET", "POST", "PUT"} {
		public(method+" "+v1+"/system/delegated/{name}", s.delegatedProfile)
	}
	authed("GET "+v1+"/system/profile-groups", store.RoleOwner, s.groupProfiles)
	authed("POST "+v1+"/system/profile-groups", store.RoleOwner, s.groupProfiles)
	authed("GET "+v1+"/system/units/{name}/profile", store.RoleOwner, s.unitProfile)
	authed("GET "+v1+"/system/units/{name}/client-config", store.RoleOwner, s.unitClientConfig)
	authed("POST "+v1+"/system/units/{name}/profile", store.RoleOwner, s.unitProfile)
	authed("PUT "+v1+"/system/units/{name}/profile", store.RoleOwner, s.unitProfile)
	authed("GET "+v1+"/system/units", store.RoleOwner, s.listUnits)
	authed("POST "+v1+"/system/units", store.RoleOwner, s.changeUnit)
	authed("GET "+v1+"/fleet/bootstrap", store.RoleOwner, s.bootstrapPlans)
	authed("POST "+v1+"/fleet/bootstrap", store.RoleOwner, s.bootstrapPlans)
	authed("PUT "+v1+"/fleet/bootstrap", store.RoleOwner, s.bootstrapPlans)
	authed("GET "+v1+"/fleet", store.RoleViewer, s.handleFleet)
	authed("POST "+v1+"/fleet", store.RoleOwner, s.enrollFleet)
	authed("DELETE "+v1+"/fleet/{nodeId}", store.RoleOwner, s.forgetFleet)
	public("GET "+v1+"/fleet/{nodeId}/challenge", s.fleetChallenge)
	public("POST "+v1+"/fleet/report", s.receiveReport)
	authed("GET "+v1+"/node/status", store.RoleViewer, s.handleStatus)
	authed("GET "+v1+"/node/identity", store.RoleViewer, s.handleIdentity)
	authed("POST "+v1+"/node/reload", store.RoleOperator, s.handleReload)
	authed("POST "+v1+"/node/doctor", store.RoleOperator, s.handleDoctor)
	authed("POST "+v1+"/node/speedtest", store.RoleOperator, s.handleSpeedTest)
	authed("GET "+v1+"/alerts", store.RoleOperator, s.handleAlertsGet)
	authed("PUT "+v1+"/alerts", store.RoleOwner, s.handleAlertsPut)
	authed("POST "+v1+"/alerts/test", store.RoleOwner, s.handleAlertsTest)
	authed("GET "+v1+"/entry-failover", store.RoleOperator, s.handleEntryFailoverGet)
	authed("PUT "+v1+"/entry-failover", store.RoleOwner, s.handleEntryFailoverPut)

	authed("GET "+v1+"/config/sections/{section}", store.RoleViewer, s.localSection)
	authed("POST "+v1+"/config/sections/{section}", store.RoleOperator, s.localSection)
	authed("PUT "+v1+"/config/sections/{section}", store.RoleOperator, s.localSection)
	authed("GET "+v1+"/config", store.RoleViewer, s.handleConfigGet)
	authed("PUT "+v1+"/config", store.RoleOperator, s.handleConfigPut)
	authed("POST "+v1+"/config/validate", store.RoleViewer, s.handleConfigValidate)
	authed("GET "+v1+"/config/history", store.RoleViewer, s.handleConfigHistory)
	authed("POST "+v1+"/config/rollback", store.RoleOperator, s.handleConfigRollback)

	authed("GET "+v1+"/system/sysctl", store.RoleViewer, s.handleSysctlGet)
	authed("POST "+v1+"/system/sysctl", store.RoleOperator, s.handleSysctlApply)

	authed("GET "+v1+"/tunnels", store.RoleViewer, s.handleTunnelsList)
	authed("POST "+v1+"/tunnels", store.RoleOperator, func(w http.ResponseWriter, r *http.Request, a *authCtx) {
		s.withIdempotency(w, r, a, s.handleTunnelCreate)
	})
	authed("POST "+v1+"/tunnels/{tunnelId}/ports", store.RoleOperator, s.handleAppendPorts)
	authed("POST "+v1+"/tunnels/{tunnelId}/start", store.RoleOperator, s.handleTunnelStart)
	authed("POST "+v1+"/tunnels/{tunnelId}/stop", store.RoleOperator, s.handleTunnelStop)
	authed("POST "+v1+"/tunnels/{tunnelId}/clone", store.RoleOperator, func(w http.ResponseWriter, r *http.Request, a *authCtx) {
		s.withIdempotency(w, r, a, s.handleTunnelClone)
	})
	authed("PUT "+v1+"/tunnels/{tunnelId}", store.RoleOperator, s.handleTunnelUpdate)
	authed("DELETE "+v1+"/tunnels/{tunnelId}", store.RoleOperator, s.handleTunnelDelete)

	authed("GET "+v1+"/tunnels/capabilities", store.RoleOperator, s.handleCapabilities)
	authed("POST "+v1+"/tunnels/preview", store.RoleOperator, s.handlePreview)
	// Pairing replies contain shared secrets. Never put them in the persistent cache.
	pairingRetries := newIdempotencyStore("")
	authed("POST "+v1+"/tunnels/wizard", store.RoleOperator, func(w http.ResponseWriter, r *http.Request, a *authCtx) {
		pairingRetries.serve(w, r, a, s.now(), s.handleTunnelWizard)
	})
	authed("POST "+v1+"/tunnels/join", store.RoleOperator, s.handleTunnelJoin)
	authed("GET "+v1+"/tunnels/{peerId}/link", store.RoleOperator, s.handleTunnelLink)

	authed("GET "+v1+"/steering", store.RoleViewer, s.handleSteeringGet)
	authed("PUT "+v1+"/steering", store.RoleOperator, s.handleSteeringPut)

	authed("GET "+v1+"/peers", store.RoleViewer, s.handlePeersList)
	authed("POST "+v1+"/peers", store.RoleOperator, s.handlePeerCreate)
	authed("GET "+v1+"/peers/{peerId}", store.RoleViewer, s.handlePeerGet)
	authed("PUT "+v1+"/peers/{peerId}", store.RoleOperator, s.handlePeerUpdate)
	authed("DELETE "+v1+"/peers/{peerId}", store.RoleOperator, s.handlePeerDelete)
	authed("PUT "+v1+"/peers/{peerId}/memberships", store.RoleOperator, s.handlePeerMemberships)
	authed("GET "+v1+"/peers/{peerId}/paths", store.RoleViewer, s.handlePeerPaths)

	authed("GET "+v1+"/stats/traffic", store.RoleViewer, s.handleTraffic)

	authed("GET "+v1+"/admins", store.RoleOwner, s.handleAdminsList)
	authed("POST "+v1+"/admins", store.RoleOwner, s.handleAdminCreate)
	authed("DELETE "+v1+"/admins/{adminId}", store.RoleOwner, s.handleAdminDelete)

	authed("GET "+v1+"/audit", store.RoleOperator, s.handleAudit)
	authed("GET "+v1+"/logs", store.RoleOperator, s.panelLogs)
	authed("GET "+v1+"/logs/live", store.RoleOperator, s.panelLogs)
	authed("GET "+v1+"/node/restart", store.RoleOwner, s.serviceRestart)
	authed("POST "+v1+"/node/restart", store.RoleOwner, s.serviceRestart)
	authed("GET "+v1+"/tunnels/{tunnelId}/restart", store.RoleViewer, s.restartTunnel)
	authed("POST "+v1+"/tunnels/{tunnelId}/restart", store.RoleOperator, s.restartTunnel)
	authed("PUT "+v1+"/tunnels/{tunnelId}/restart", store.RoleOperator, s.restartTunnel)
	authed("GET "+v1+"/alerts/rules", store.RoleOperator, s.alertRules)
	authed("PUT "+v1+"/alerts/rules", store.RoleOwner, s.alertRules)
	authed("GET "+v1+"/peers/{peerId}/trials", store.RoleOperator, s.trialPermission)
	authed("PUT "+v1+"/peers/{peerId}/trials", store.RoleOwner, s.trialPermission)
	authed("POST "+v1+"/peers/{peerId}/trials", store.RoleOperator, s.trial)
	authed("DELETE "+v1+"/peers/{peerId}/trials", store.RoleOperator, s.trial)
	authed("GET "+v1+"/node/update", store.RoleOwner, s.updatePanel)
	authed("POST "+v1+"/node/update", store.RoleOwner, s.updatePanel)
	authed("GET "+v1+"/node/certificates", store.RoleOwner, s.certificatePanel)
	authed("POST "+v1+"/node/certificates", store.RoleOwner, s.certificatePanel)
	authed("GET "+v1+"/recovery", store.RoleViewer, s.recoveryPanel)
	authed("POST "+v1+"/recovery", store.RoleOwner, s.recoveryPanel)
	authed("GET "+v1+"/peers/{peerId}/shared", store.RoleOperator, s.sharedPanel)
	authed("PUT "+v1+"/peers/{peerId}/shared", store.RoleOwner, s.sharedPanel)
	authed("POST "+v1+"/peers/{peerId}/shared", store.RoleOperator, s.sharedPanel)
	authed("GET "+v1+"/ws", store.RoleViewer, s.handleWS)

	// Anything else under the API prefix is a 404 in JSON, not the panel.
	public(v1+"/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	mux.Handle("/", s.staticHandler())

	return s.recoveryGate(s.allowIPs(s.basePathGate(s.securityHeaders(headIsRead(mux)))))
}
