package master

// MasterVersion is the independently released control-plane version.
// Do not bump proto.AgentVersion for Master-only features: that version is
// used to decide whether remote Agents need an automatic upgrade.
const MasterVersion = "0.8.12"
