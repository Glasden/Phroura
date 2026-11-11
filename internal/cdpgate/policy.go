package cdpgate

// verdict is what the gateway does with a client's command (protocol §5.7).
type verdict int

const (
	deny    verdict = iota // answer an error; the zero value, for methods not listed
	forward                // send it to the browser
	local                  // answer {} without telling the browser
	special                // the gateway handles it itself (targets, navigation)
)

// sessionMethods are the commands a tab's session may send, method by
// method; anything else is refused. They act on the page of the tab, or
// on the frames and workers under it. Gathered from what agent-browser
// 0.42.0 calls (S19, and the method names in its binary) plus what reads or
// drives a page the same way; nothing here reaches this machine's files,
// other tabs, the profile's cookies or the window.
var sessionMethods = map[string]verdict{
	// Page. navigate and setDocumentContent's frames are checked; the tab's
	// own navigations all pass through the terminal's address rules too.
	"Page.enable": forward, "Page.disable": forward, "Page.navigate": special,
	"Page.reload": forward, "Page.stopLoading": forward, "Page.getFrameTree": forward,
	"Page.getResourceTree": forward, "Page.getLayoutMetrics": forward,
	"Page.getNavigationHistory": forward, "Page.navigateToHistoryEntry": forward,
	"Page.captureScreenshot": forward, "Page.printToPDF": forward,
	"Page.addScriptToEvaluateOnNewDocument": forward, "Page.removeScriptToEvaluateOnNewDocument": forward,
	"Page.createIsolatedWorld": forward, "Page.handleJavaScriptDialog": forward,
	"Page.setLifecycleEventsEnabled": forward, "Page.setDocumentContent": forward,
	"Page.startScreencast": forward, "Page.stopScreencast": forward, "Page.screencastFrameAck": forward,
	"Page.setBypassCSP": forward,
	"Page.bringToFront": local, // would raise the window (protocol §5.6)

	"Runtime.enable": forward, "Runtime.disable": forward, "Runtime.evaluate": forward,
	"Runtime.callFunctionOn": forward, "Runtime.awaitPromise": forward,
	"Runtime.releaseObject": forward, "Runtime.releaseObjectGroup": forward,
	"Runtime.getProperties": forward, "Runtime.addBinding": forward, "Runtime.removeBinding": forward,
	"Runtime.runIfWaitingForDebugger": forward, "Runtime.discardConsoleEntries": forward,

	"DOM.enable": forward, "DOM.disable": forward, "DOM.getDocument": forward,
	"DOM.querySelector": forward, "DOM.querySelectorAll": forward, "DOM.describeNode": forward,
	"DOM.getBoxModel": forward, "DOM.getContentQuads": forward, "DOM.resolveNode": forward,
	"DOM.requestNode": forward, "DOM.requestChildNodes": forward, "DOM.scrollIntoViewIfNeeded": forward,
	"DOM.getFrameOwner": forward, "DOM.getNodeForLocation": forward, "DOM.getOuterHTML": forward,
	"DOM.getAttributes": forward, "DOM.pushNodesByBackendIdsToFrontend": forward, "DOM.focus": forward,
	"DOM.removeAttribute": forward, "DOM.removeNode": forward, "DOM.setAttributeValue": forward,
	"DOM.setAttributesAsText": forward, "DOM.setNodeValue": forward, "DOM.setOuterHTML": forward,

	"DOMSnapshot.enable": forward, "DOMSnapshot.disable": forward, "DOMSnapshot.captureSnapshot": forward,

	"Input.dispatchMouseEvent": forward, "Input.dispatchKeyEvent": forward, "Input.insertText": forward,
	"Input.dispatchTouchEvent": forward, "Input.imeSetComposition": forward,
	"Input.synthesizeScrollGesture": forward, "Input.synthesizeTapGesture": forward,

	"Accessibility.enable": forward, "Accessibility.disable": forward,
	"Accessibility.getFullAXTree": forward, "Accessibility.getPartialAXTree": forward,
	"Accessibility.queryAXTree": forward, "Accessibility.getChildAXNodes": forward,
	"Accessibility.getRootAXNode": forward, "Accessibility.getAXNodeAndAncestors": forward,

	// Network and Fetch stay per tab. The gateway turns them off while the
	// user drives and back on after (protocol §5.7, control).
	"Network.enable": forward, "Network.disable": forward, "Network.setExtraHTTPHeaders": forward,
	"Network.getResponseBody": forward, "Network.emulateNetworkConditions": forward,
	"Network.setUserAgentOverride": forward, "Network.setCacheDisabled": forward,
	"Network.setBypassServiceWorker": forward, "Network.setBlockedURLs": forward,
	"Fetch.enable": forward, "Fetch.disable": forward, "Fetch.continueRequest": forward,
	"Fetch.failRequest": forward, "Fetch.fulfillRequest": forward, "Fetch.continueWithAuth": forward,
	"Fetch.continueResponse": forward, "Fetch.getResponseBody": forward,

	"Emulation.setDeviceMetricsOverride": forward, "Emulation.clearDeviceMetricsOverride": forward,
	"Emulation.setEmulatedMedia": forward, "Emulation.setGeolocationOverride": forward,
	"Emulation.clearGeolocationOverride": forward, "Emulation.setTimezoneOverride": forward,
	"Emulation.setLocaleOverride": forward, "Emulation.setUserAgentOverride": forward,
	"Emulation.setTouchEmulationEnabled": forward, "Emulation.setEmitTouchEventsForMouse": forward,
	"Emulation.setDefaultBackgroundColorOverride": forward, "Emulation.setFocusEmulationEnabled": forward,
	"Emulation.setCPUThrottlingRate": forward, "Emulation.setScrollbarsHidden": forward,

	"CSS.enable": forward, "CSS.disable": forward, "CSS.getComputedStyleForNode": forward,
	"CSS.getMatchedStylesForNode": forward, "CSS.addRule": forward, "CSS.createStyleSheet": forward,
	"CSS.setStyleSheetText": forward, "CSS.getStyleSheetText": forward,

	"Overlay.enable": forward, "Overlay.disable": forward, "Overlay.highlightNode": forward,
	"Overlay.highlightRect": forward, "Overlay.hideHighlight": forward,

	"Log.enable": forward, "Log.disable": forward, "Log.clear": forward,
	"Console.enable": forward, "Console.disable": forward, "Console.clearMessages": forward,
	"Performance.enable": forward, "Performance.disable": forward, "Performance.getMetrics": forward,
	"Inspector.enable": forward, "Inspector.disable": forward,
	"Security.enable": forward, "Security.disable": forward,
	"Audits.enable": forward, "Audits.disable": forward,

	"DOMStorage.enable": forward, "DOMStorage.disable": forward, "DOMStorage.getDOMStorageItems": forward,
	"DOMStorage.setDOMStorageItem": forward, "DOMStorage.removeDOMStorageItem": forward, "DOMStorage.clear": forward,

	// Streams the browser handed out, such as printToPDF's.
	"IO.read": forward, "IO.close": forward,

	"WebMCP.enable": forward, "WebMCP.disable": forward, "WebMCP.invokeTool": forward,
	"WebMCP.cancelInvocation": forward,

	// In a tab's session these cover its own frames and workers.
	"Target.setAutoAttach": forward, "Target.detachFromTarget": forward,
}

// browserMethods are the commands a client may send without a session, to
// the whole browser. Target commands the gateway answers about its own
// tabs; the rest would reach other tabs, the window, this machine's files
// or the profile.
var browserMethods = map[string]verdict{
	"Browser.getVersion":        forward,
	"Target.setDiscoverTargets": forward, // the events are filtered
	"Target.detachFromTarget":   special, // sessions of the connection only
	"Target.getTargets":         special,
	"Target.getTargetInfo":      special,
	"Target.attachToTarget":     special,
	"Target.createTarget":       special,
	"Target.closeTarget":        special,
	// Answered with {} so that agent-browser's fixed steps go on (S19).
	"Browser.close":               local,
	"Browser.setDownloadBehavior": local, // downloads are not done yet
	"Browser.setContentsSize":     local, // would resize the window
	"Target.activateTarget":       local, // would raise the tab (protocol §5.6)
	"Target.setAutoAttach":        local, // would attach to the user's tabs
}

// refusals are the reasons given for the methods §5.7 names as refused;
// other unlisted methods get a generic one.
var refusals = map[string]string{
	"DOM.setFileInputFiles":                "uploads are not available yet",
	"Page.setDownloadBehavior":             "downloads are not available yet",
	"Page.setInterceptFileChooserDialog":   "uploads are not available yet",
	"Input.dispatchDragEvent":              "it can carry files of the user's computer",
	"Network.getAllCookies":                "cookies belong to the user's whole profile",
	"Network.getCookies":                   "cookies belong to the user's whole profile",
	"Network.setCookie":                    "cookies belong to the user's whole profile",
	"Network.setCookies":                   "cookies belong to the user's whole profile",
	"Network.deleteCookies":                "cookies belong to the user's whole profile",
	"Network.clearBrowserCookies":          "cookies belong to the user's whole profile",
	"Network.clearBrowserCache":            "the cache belongs to the user's whole profile",
	"Network.loadNetworkResource":          "it fetches outside the page",
	"Browser.grantPermissions":             "permissions belong to the user's whole profile",
	"Browser.getWindowForTarget":           "the window is the terminal's",
	"Target.createBrowserContext":          "tabs live in the terminal's profile",
	"Security.setIgnoreCertificateErrors":  "it would leave the tab unsafe for the user",
	"Emulation.setScriptExecutionDisabled": "it would leave the tab broken for the user",
	"Input.setIgnoreInputEvents":           "it would lock the user out of the tab",
	"Page.crash":                           "it would break the tab for the user",
}

// sessionVerdict decides a command sent in a tab's session. Browser-wide
// methods sent in a session get the same answer as without one.
func sessionVerdict(method string) verdict {
	if v, ok := sessionMethods[method]; ok {
		return v
	}
	if v, ok := browserMethods[method]; ok {
		return v
	}
	return deny
}

// refusal is the error message of a refused method.
func refusal(method string) string {
	why, ok := refusals[method]
	if !ok {
		why = "it is not on Phroura's list"
	}
	return "Phroura: " + method + " is not available: " + why
}
