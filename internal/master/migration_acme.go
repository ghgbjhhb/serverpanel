package master

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

const migrationACMEHome = migrationRoot + "/acme"

func acmeValue(text, key string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, key+"=") {
			return strings.Trim(strings.TrimPrefix(line, key+"="), "'\"")
		}
	}
	return ""
}

func acmeSet(text, key, value string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, key+"=") {
			lines[i] = key + "='" + value + "'"
			return strings.Join(lines, "\n")
		}
	}
	return text + "\n" + key + "='" + value + "'\n"
}

// Migrate only the ACME account and the certificate actually used by Master,
// never the certificate directories or renewal jobs of other businesses.
func prepareMigrationACME(ctx context.Context, stage, cert, key string, spec *migrationSpec) error {
	spec.Warning = "SSL 证书已包含；未找到可自动迁移的续期配置，请在新面板部署后确认续期。"
	for _, home := range []string{migrationACMEHome, "/root/.acme.sh"} {
		files, err := filepath.Glob(filepath.Join(home, "*", "*.conf"))
		if err != nil {
			return err
		}
		for _, conf := range files {
			raw, err := os.ReadFile(conf)
			if err != nil {
				return err
			}
			text := string(raw)
			if acmeValue(text, "Le_RealFullChainPath") != cert || acmeValue(text, "Le_RealKeyPath") != key {
				continue
			}
			webroot := acmeValue(text, "Le_Webroot")
			if !strings.HasPrefix(webroot, "dns_") && !filepath.IsAbs(webroot) {
				spec.Warning = "证书已迁移；ACME 续期模式需要手动配置。"
				return nil
			}
			for _, field := range []string{"Le_PreHook", "Le_PostHook", "Le_RenewHook", "Le_ReloadCmd"} {
				if acmeValue(text, field) != "" {
					spec.Warning = "证书已迁移；源证书包含自定义续期命令，请在目标机配置续期。"
					return nil
				}
			}
			// HTTP-01 requires each SAN to resolve to this panel. Avoid
			// accidentally taking over renewal for unrelated domains.
			if filepath.IsAbs(webroot) && acmeValue(text, "Le_Alt") != "" && acmeValue(text, "Le_Alt") != "no" {
				spec.Warning = "证书已迁移；多域名 HTTP-01 续期需手动确认。"
				return nil
			}
			dst := filepath.Join(stage, "acme")
			if err := os.MkdirAll(dst, 0700); err != nil {
				return err
			}
			for _, rel := range []string{"acme.sh", "account.conf", "ca", "dnsapi", filepath.Base(filepath.Dir(conf))} {
				src := filepath.Join(home, rel)
				if _, err := os.Stat(src); os.IsNotExist(err) && rel != "acme.sh" && rel != filepath.Base(filepath.Dir(conf)) {
					continue
				}
				if err := migrationCommand(ctx, "cp", "-a", src, filepath.Join(dst, rel)); err != nil {
					return err
				}
			}
			for k, v := range map[string]string{"Le_RealKeyPath": spec.KeyFile, "Le_RealFullChainPath": spec.CertFile, "Le_RealCertPath": "", "Le_RealCACertPath": "", "Le_ReloadCmd": ""} {
				text = acmeSet(text, k, v)
			}
			if filepath.IsAbs(webroot) {
				text = acmeSet(text, "Le_Webroot", migrationRoot+"/acme-webroot")
				if err := os.MkdirAll(filepath.Join(stage, "acme-webroot", ".well-known", "acme-challenge"), 0755); err != nil {
					return err
				}
				spec.Webroot = true
			}
			text = strings.ReplaceAll(text, home, migrationACMEHome)
			if err := os.WriteFile(filepath.Join(dst, filepath.Base(filepath.Dir(conf)), filepath.Base(conf)), []byte(text), 0600); err != nil {
				return err
			}
			account := filepath.Join(dst, "account.conf")
			if b, err := os.ReadFile(account); err == nil {
				if err := os.WriteFile(account, []byte(strings.ReplaceAll(string(b), home, migrationACMEHome)), 0600); err != nil {
					return err
				}
			}
			spec.ACME = true
			spec.Warning = ""
			return nil
		}
	}
	return nil
}

func activateMigrationACME(ctx context.Context) error {
	const unit = "[Unit]\nDescription=Server Panel SSL renewal\nAfter=network-online.target\n\n[Service]\nType=oneshot\nExecStart=/opt/server-panel/acme/acme.sh --cron --home /opt/server-panel/acme --config-home /opt/server-panel/acme\n"
	const timer = "[Unit]\nDescription=Server Panel SSL renewal timer\n\n[Timer]\nOnCalendar=daily\nPersistent=true\nRandomizedDelaySec=1h\n\n[Install]\nWantedBy=timers.target\n"
	if err := os.WriteFile("/etc/systemd/system/server-panel-acme.service", []byte(unit), 0644); err != nil {
		return err
	}
	if err := os.WriteFile("/etc/systemd/system/server-panel-acme.timer", []byte(timer), 0644); err != nil {
		return err
	}
	if err := migrationCommand(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	return migrationCommand(ctx, "systemctl", "enable", "--now", "server-panel-acme.timer")
}
