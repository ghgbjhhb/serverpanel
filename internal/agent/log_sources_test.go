package agent

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSystemdUnits(t *testing.T) {
	input := strings.Join([]string{
		"  UNIT LOAD ACTIVE SUB DESCRIPTION",
		"nginx.service loaded active running A high performance web server",
		"ssh.service loaded active running OpenSSH server",
		"nginx.service loaded active running duplicate",
		"user@1000.service loaded active running User manager",
		"systemd-journald.service loaded active running Journal",
		"evil;rm.service loaded active running injected",
		"other.timer loaded active waiting timer unit",
	}, "\n")
	got := parseSystemdUnits(input)
	want := []string{
		"nginx.service", "ssh.service", "systemd-journald.service", "user@1000.service",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSystemdUnits: got %v want %v", got, want)
	}
}

func TestParseSystemdUnitsLimit(t *testing.T) {
	lines := make([]string, 0, logSourcesMaxServices+10)
	for i := 0; i < logSourcesMaxServices+10; i++ {
		lines = append(lines, "svc"+string(rune('a'+i%26))+"-"+string(rune('a'+i/26))+".service loaded active running desc")
	}
	got := parseSystemdUnits(strings.Join(lines, "\n"))
	if len(got) != logSourcesMaxServices {
		t.Fatalf("systemd unit limit: got %d want %d", len(got), logSourcesMaxServices)
	}
}

func TestParseDockerNames(t *testing.T) {
	input := "web-api\nnginx\ndb\nweb-api\n\n evil;reboot \nmy_container_1\n"
	got := parseDockerNames(input)
	want := []string{"db", "my_container_1", "nginx", "web-api"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseDockerNames: got %v want %v", got, want)
	}
}

func TestParseDockerNamesLimit(t *testing.T) {
	lines := make([]string, 0, logSourcesMaxContainers+20)
	for i := 0; i < logSourcesMaxContainers+20; i++ {
		lines = append(lines, "container-"+string(rune('a'+i%26))+"-"+string(rune('a'+i/26)))
	}
	got := parseDockerNames(strings.Join(lines, "\n"))
	if len(got) != logSourcesMaxContainers {
		t.Fatalf("docker names limit: got %d want %d", len(got), logSourcesMaxContainers)
	}
}

func TestParseEventChannelsPriority(t *testing.T) {
	input := "CustomChannel\nApplication\nSystem\nSecurity\nZChannel\nSystem\n"
	got := parseEventChannels(input)
	want := []string{"System", "Application", "Security", "CustomChannel", "ZChannel"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseEventChannels: got %v want %v", got, want)
	}
}

func TestParseEventChannelsFiltersInjection(t *testing.T) {
	input := "System\nApplication\nSecurity\nfoo;bar\nbad|name\n$(whoami)\n`id`\nnormal-channel\n"
	got := parseEventChannels(input)
	want := []string{"System", "Application", "Security", "normal-channel"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseEventChannels injection: got %v want %v", got, want)
	}
}
