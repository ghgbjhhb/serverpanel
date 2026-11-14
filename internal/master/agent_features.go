package master

func (a *App) agentSupports(serverID, feature string) bool {
	connection, ok := a.Hub.Get(serverID)
	if !ok {
		return false
	}
	connection.mu.Lock()
	defer connection.mu.Unlock()
	return connection.features[feature]
}
