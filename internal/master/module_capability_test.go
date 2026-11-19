package master

import "testing"

func TestCheckServerCapabilityForModuleWrites(t *testing.T) {
	app := testApp(t)
	server := Server{ID: "module-capability", AgentFeatures: `["capabilities.v1","firewall.linux.v1"]`}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	check := func(feature string, want bool) {
		t.Helper()
		got, err := app.CheckServerCapability(server.ID, feature)
		if err != nil || got != want {
			t.Fatalf("feature %s: got %v, %v; want %v", feature, got, err, want)
		}
	}
	// Offline uses the last complete capability set, allowing supported
	// configuration updates for replay when the agent reconnects.
	check("firewall.linux.v1", true)
	check("realm.linux.v1", false)

	// A current registered connection takes precedence over stale DB state.
	ac := &AgentConn{features: map[string]bool{capabilitySet: true, "realm.linux.v1": true}}
	app.Hub.agents[server.ID] = ac
	check("firewall.linux.v1", false)
	check("realm.linux.v1", true)

	// During registration use the saved set, not an incomplete empty map.
	ac.awaitingRegister = true
	check("firewall.linux.v1", true)
	delete(app.Hub.agents, server.ID)
	if err := app.DB.Model(&server).Update("agent_features", `[]`).Error; err != nil {
		t.Fatal(err)
	}
	// Legacy agents did not publish complete capability sets.
	check("realm.linux.v1", true)
}
