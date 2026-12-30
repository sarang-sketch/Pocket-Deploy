package manifest

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// GoogleCredentialsURL points authors to Google Cloud OAuth credentials management.
	GoogleCredentialsURL = "https://console.cloud.google.com/apis/credentials"
	// FirebaseConsoleURL points authors to the Firebase console.
	FirebaseConsoleURL = "https://console.firebase.google.com/"
	// FirebaseEmulatorDocsURL points authors to Firebase Local Emulator Suite docs.
	FirebaseEmulatorDocsURL = "https://firebase.google.com/docs/emulator-suite"
	// CloudRunConsoleURL points authors to Google Cloud Run.
	CloudRunConsoleURL = "https://console.cloud.google.com/run"
	// CloudSQLConsoleURL points authors to Google Cloud SQL.
	CloudSQLConsoleURL = "https://console.cloud.google.com/sql"
)

// GoogleCheck represents a single layer readiness check in the Google-backed full-stack profile.
type GoogleCheck struct {
	Layer       string `json:"layer"`
	Status      string `json:"status"`
	Message     string `json:"message"`
	ProviderURL string `json:"providerUrl,omitempty"`
}

// GoogleProfileReport summarizes Google-managed database, auth, emulator, and deploy readiness.
// Secret environment variable values are never stored or included in messages.
type GoogleProfileReport struct {
	Enabled             bool          `json:"enabled"`
	Configured          bool          `json:"configured"`
	DatabaseProduct     string        `json:"databaseProduct"`
	AuthProvider        string        `json:"authProvider"`
	DeployTarget        string        `json:"deployTarget"`
	EmulatorConfigFound bool          `json:"emulatorConfigFound"`
	EmulatorAvailable   bool          `json:"emulatorAvailable"`
	LANCallbackWarning  bool          `json:"lanCallbackWarning"`
	MissingEnvKeys      []string      `json:"missingEnvKeys"`
	Checks              []GoogleCheck `json:"checks"`
}

// ValidateGoogleProfile evaluates Google-backed database, auth, emulator, and deploy settings.
// It inspects only env var presence via envLookup and never logs, stores, or echoes secret values.
func ValidateGoogleProfile(m *Manifest, projectDir string, lanIP string, envLookup func(string) (string, bool)) GoogleProfileReport {
	report := GoogleProfileReport{
		Configured:      true,
		DatabaseProduct: "none",
		AuthProvider:    "none",
		DeployTarget:    "none",
		MissingEnvKeys:  []string{},
		Checks:          []GoogleCheck{},
	}
	if envLookup == nil {
		envLookup = os.LookupEnv
	}
	if m == nil {
		return report
	}

	if m.Database != nil && m.Database.Type != "" {
		report.DatabaseProduct = m.Database.Type
	}
	if m.Auth != nil && m.Auth.Provider != "" {
		report.AuthProvider = m.Auth.Provider
	}
	if m.Deploy != nil && m.Deploy.Target != "" {
		report.DeployTarget = m.Deploy.Target
	}

	missingSet := map[string]bool{}
	envPresent := func(key string) bool {
		val, ok := envLookup(key)
		return ok && strings.TrimSpace(val) != ""
	}
	recordMissing := func(key string) {
		if key != "" {
			missingSet[key] = true
		}
	}
	addCheck := func(layer, status, message, providerURL string) {
		report.Checks = append(report.Checks, GoogleCheck{
			Layer:       layer,
			Status:      status,
			Message:     message,
			ProviderURL: providerURL,
		})
	}

	var absRoot, realRoot string
	if projectDir != "" {
		if abs, err := filepath.Abs(projectDir); err == nil {
			absRoot = abs
			if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
				realRoot = resolved
			} else {
				realRoot = abs
			}
		}
	}

	firebaseConfigFound, emulatorConfigFound := inspectFirebaseConfig(absRoot, realRoot)
	report.EmulatorConfigFound = emulatorConfigFound
	if _, err := exec.LookPath("firebase"); err == nil {
		report.EmulatorAvailable = true
	}

	report.Enabled = report.AuthProvider == "google-oauth" ||
		report.AuthProvider == "firebase-auth" ||
		report.DatabaseProduct == "firestore" ||
		report.DatabaseProduct == "rtdb" ||
		report.DatabaseProduct == "cloudsql" ||
		report.DeployTarget == "firebase-hosting" ||
		report.DeployTarget == "cloud-run" ||
		firebaseConfigFound

	// Database layer: treat Firestore, Realtime Database, and Cloud SQL as distinct products.
	switch report.DatabaseProduct {
	case "firestore":
		if absRoot != "" {
			if fileExists(filepath.Join(absRoot, "firestore.rules")) {
				addCheck("database", "ready", "Cloud Firestore declared (document database). Review firestore.rules and composite indexes before creating or migrating data; Firestore is not interchangeable with Realtime Database or Cloud SQL.", FirebaseConsoleURL)
			} else {
				addCheck("database", "warning", "Cloud Firestore declared (document database), but firestore.rules was not found. Define and review security rules explicitly before launching; Firestore is not interchangeable with Realtime Database or Cloud SQL.", FirebaseConsoleURL)
			}
		} else {
			addCheck("database", "warning", "Cloud Firestore declared (document database). Provide firestore.rules and review rules/indexes before creating or migrating data; Firestore is not interchangeable with Realtime Database or Cloud SQL.", FirebaseConsoleURL)
		}
	case "rtdb":
		if absRoot != "" {
			if fileExists(filepath.Join(absRoot, "database.rules.json")) {
				addCheck("database", "ready", "Firebase Realtime Database declared (JSON tree database). Review database.rules.json before launching; Realtime Database is not interchangeable with Cloud Firestore or Cloud SQL.", FirebaseConsoleURL)
			} else {
				addCheck("database", "warning", "Firebase Realtime Database declared (JSON tree database), but database.rules.json was not found. Define explicit rules before launching; Realtime Database is not interchangeable with Cloud Firestore or Cloud SQL.", FirebaseConsoleURL)
			}
		} else {
			addCheck("database", "warning", "Firebase Realtime Database declared (JSON tree database). Provide database.rules.json and review rules before launching; Realtime Database is not interchangeable with Cloud Firestore or Cloud SQL.", FirebaseConsoleURL)
		}
	case "cloudsql":
		msg := "Cloud SQL declared (managed relational SQL database). Configure explicit schema migrations, IAM/Auth Proxy access, and instance lifecycle before launch; Cloud SQL is not interchangeable with Cloud Firestore or Realtime Database."
		status := "warning"
		if m.Database != nil && m.Database.MigrationsDir != "" {
			status = "ready"
			msg = fmt.Sprintf("Cloud SQL declared (managed relational SQL database) with migrationsDir %q. Review and apply SQL migrations explicitly before launch; Cloud SQL is not interchangeable with Cloud Firestore or Realtime Database.", m.Database.MigrationsDir)
		}
		addCheck("database", status, msg, CloudSQLConsoleURL)
	default:
		addCheck("database", "not-configured", "No Google-managed database product is configured.", "")
	}

	// Authentication layer.
	switch report.AuthProvider {
	case "google-oauth":
		if m.Auth.ClientIDEnv == "" {
			addCheck("auth", "error", "Google OAuth requires auth.clientIdEnv naming the OAuth client ID environment variable.", GoogleCredentialsURL)
		} else if !envPresent(m.Auth.ClientIDEnv) {
			recordMissing(m.Auth.ClientIDEnv)
			addCheck("auth", "error", fmt.Sprintf("Missing required environment variable %s for Google OAuth client ID.", m.Auth.ClientIDEnv), GoogleCredentialsURL)
		} else {
			addCheck("auth", "ready", fmt.Sprintf("Google OAuth client ID variable %s is set.", m.Auth.ClientIDEnv), GoogleCredentialsURL)
		}

		if m.Auth.ClientSecretEnv == "" {
			addCheck("auth", "error", "Google OAuth requires auth.clientSecretEnv naming the OAuth client secret environment variable.", GoogleCredentialsURL)
		} else if !envPresent(m.Auth.ClientSecretEnv) {
			recordMissing(m.Auth.ClientSecretEnv)
			addCheck("auth", "error", fmt.Sprintf("Missing required environment variable %s for Google OAuth client secret.", m.Auth.ClientSecretEnv), GoogleCredentialsURL)
		} else {
			addCheck("auth", "ready", fmt.Sprintf("Google OAuth client secret variable %s is set.", m.Auth.ClientSecretEnv), GoogleCredentialsURL)
		}

		checkAuthCallbackAndOrigins(m.Auth, lanIP, GoogleCredentialsURL, &report, addCheck)

	case "firebase-auth":
		if m.Auth.ClientIDEnv == "" {
			addCheck("auth", "warning", "Firebase Authentication is declared without auth.clientIdEnv. Declare the public web/OAuth client configuration variable name to verify setup before launch.", FirebaseConsoleURL)
		} else if !envPresent(m.Auth.ClientIDEnv) {
			recordMissing(m.Auth.ClientIDEnv)
			addCheck("auth", "error", fmt.Sprintf("Missing required environment variable %s for Firebase Authentication.", m.Auth.ClientIDEnv), FirebaseConsoleURL)
		} else {
			addCheck("auth", "ready", fmt.Sprintf("Firebase Authentication variable %s is set.", m.Auth.ClientIDEnv), FirebaseConsoleURL)
		}

		if m.Auth.ClientSecretEnv != "" {
			if !envPresent(m.Auth.ClientSecretEnv) {
				recordMissing(m.Auth.ClientSecretEnv)
				addCheck("auth", "error", fmt.Sprintf("Missing required environment variable %s for Firebase Authentication server secret.", m.Auth.ClientSecretEnv), GoogleCredentialsURL)
			} else {
				addCheck("auth", "ready", fmt.Sprintf("Firebase Authentication secret variable %s is set.", m.Auth.ClientSecretEnv), GoogleCredentialsURL)
			}
		}

		checkAuthCallbackAndOrigins(m.Auth, lanIP, FirebaseConsoleURL, &report, addCheck)

	default:
		addCheck("auth", "not-configured", "No Google authentication provider is configured.", "")
	}

	// Local Emulator Suite layer.
	usesFirebase := (m.Database != nil && m.Database.Emulator) ||
		report.AuthProvider == "firebase-auth" ||
		report.DatabaseProduct == "firestore" ||
		report.DatabaseProduct == "rtdb" ||
		report.DeployTarget == "firebase-hosting" ||
		firebaseConfigFound
	if usesFirebase {
		switch {
		case !emulatorConfigFound:
			addCheck("emulator", "warning", "No firebase.json \"emulators\" block found. Add Firebase Local Emulator Suite configuration to test Auth, rules, storage, and functions locally before deploying.", FirebaseEmulatorDocsURL)
		case !report.EmulatorAvailable:
			addCheck("emulator", "warning", "firebase.json emulator config detected, but the \"firebase\" CLI was not found on PATH.", FirebaseEmulatorDocsURL)
		default:
			addCheck("emulator", "ready", "firebase.json emulator configuration detected and \"firebase\" CLI is available on PATH.", FirebaseEmulatorDocsURL)
		}
	} else {
		addCheck("emulator", "not-configured", "Firebase Local Emulator Suite is not required by the current configuration.", FirebaseEmulatorDocsURL)
	}

	// Deployment target layer.
	switch report.DeployTarget {
	case "firebase-hosting":
		if m.Deploy == nil || m.Deploy.ProjectIDEnv == "" {
			addCheck("deploy", "warning", "Firebase Hosting deploy target has no deploy.projectIdEnv declared. Verify billing, quotas, and project identity before deploying.", FirebaseConsoleURL)
		} else if !envPresent(m.Deploy.ProjectIDEnv) {
			recordMissing(m.Deploy.ProjectIDEnv)
			addCheck("deploy", "error", fmt.Sprintf("Missing required environment variable %s for Firebase Hosting project ID. Check billing and quota requirements in the Firebase console.", m.Deploy.ProjectIDEnv), FirebaseConsoleURL)
		} else {
			addCheck("deploy", "ready", fmt.Sprintf("Firebase Hosting target configured (%s is set). Confirm billing, quotas, and hosting rules before deployment.", m.Deploy.ProjectIDEnv), FirebaseConsoleURL)
		}

	case "cloud-run":
		if m.Deploy == nil || m.Deploy.ProjectIDEnv == "" {
			addCheck("deploy", "warning", "Cloud Run deploy target has no deploy.projectIdEnv declared. Verify billing, IAM, and quota requirements before deploying.", CloudRunConsoleURL)
		} else if !envPresent(m.Deploy.ProjectIDEnv) {
			recordMissing(m.Deploy.ProjectIDEnv)
			addCheck("deploy", "error", fmt.Sprintf("Missing required environment variable %s for Cloud Run project ID. Check billing and quota requirements in Google Cloud.", m.Deploy.ProjectIDEnv), CloudRunConsoleURL)
		} else {
			addCheck("deploy", "ready", fmt.Sprintf("Cloud Run target configured (%s is set). Confirm billing, quotas, and service identity before deployment.", m.Deploy.ProjectIDEnv), CloudRunConsoleURL)
		}
		if m.Deploy == nil || strings.TrimSpace(m.Deploy.Region) == "" {
			addCheck("deploy", "warning", "Cloud Run deploy target has no explicit region configured.", CloudRunConsoleURL)
		}

	default:
		addCheck("deploy", "not-configured", "No Google-hosted deployment target is configured.", "")
	}

	if len(missingSet) > 0 {
		keys := make([]string, 0, len(missingSet))
		for k := range missingSet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		report.MissingEnvKeys = keys
	}
	report.Configured = true
	if report.Enabled {
		for _, chk := range report.Checks {
			if chk.Status == "error" {
				report.Configured = false
				break
			}
		}
	}
	return report
}

func checkAuthCallbackAndOrigins(auth *AuthConfig, lanIP, providerURL string, report *GoogleProfileReport, addCheck func(layer, status, message, providerURL string)) {
	if auth.CallbackPath == "" {
		addCheck("auth", "warning", "No auth.callbackPath configured. Register an exact callback path and redirect URL for local, preview, and production environments.", providerURL)
	} else {
		addCheck("auth", "ready", fmt.Sprintf("Callback path %q declared; register the exact redirect URL for each active origin.", auth.CallbackPath), providerURL)
	}

	if len(auth.AllowedOrigins) == 0 {
		addCheck("auth", "warning", "No auth.allowedOrigins declared. List exact allowed origins for local, preview, and production environments.", providerURL)
	}

	trimmedLAN := strings.TrimSpace(lanIP)
	if trimmedLAN != "" && trimmedLAN != "127.0.0.1" && trimmedLAN != "::1" && !strings.EqualFold(trimmedLAN, "localhost") {
		if !originsCoverHost(auth.AllowedOrigins, trimmedLAN) {
			report.LANCallbackWarning = true
			msg := fmt.Sprintf("LAN callback warning: no auth.allowedOrigins entry matches active LAN IP %s. A phone resolving the LAN IP accesses a different origin from localhost or a preview domain; add a matching LAN/tunnel origin and redirect URL or use an explicit local-only fallback.", trimmedLAN)
			if len(auth.AllowedOrigins) == 0 {
				msg = fmt.Sprintf("LAN callback warning: auth.allowedOrigins is empty while active LAN IP is %s. A phone resolving the LAN IP needs a matching LAN/tunnel origin and redirect URL or an explicit local-only fallback.", trimmedLAN)
			}
			addCheck("auth", "warning", msg, providerURL)
		}
	}
}

func originsCoverHost(origins []string, targetHost string) bool {
	target := strings.Trim(strings.ToLower(strings.TrimSpace(targetHost)), "[]")
	if target == "" {
		return false
	}
	for _, raw := range origins {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		host := strings.Trim(strings.ToLower(u.Hostname()), "[]")
		if host != "" && host == target {
			return true
		}
	}
	return false
}

func inspectFirebaseConfig(absRoot, realRoot string) (configFound bool, emulatorConfigFound bool) {
	if absRoot == "" {
		return false, false
	}
	cfgPath, err := resolveSafeRelPath(absRoot, realRoot, "firebase.json")
	if err != nil {
		return false, false
	}
	data, ok := readBoundedFile(cfgPath, MaxManifestBytes)
	if !ok {
		return false, false
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(data, &parsed); err != nil {
		return true, false
	}
	rawEmu, exists := parsed["emulators"]
	if !exists {
		return true, false
	}
	var emulators map[string]any
	if err := json.Unmarshal(rawEmu, &emulators); err != nil || len(emulators) == 0 {
		return true, false
	}
	return true, true
}
