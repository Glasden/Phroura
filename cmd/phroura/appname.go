//go:build !e2e

package main

// appName is the name mygo keeps the app's data under (%AppData%\<name>,
// %LocalAppData%\<name>\WebView2) and the brand in the window title. Test
// builds use another (e2e.go).
const appName = "Phroura"
