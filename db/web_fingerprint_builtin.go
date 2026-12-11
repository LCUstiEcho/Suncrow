package db

import (
	"fmt"
	"strings"
)

// builtinFingerprintVersion lets a later release add rules without touching the
// previous pack. Seeding is idempotent on (name, source), so a version bump only
// inserts the rules that are new in this build.
const builtinFingerprintVersion = "1"

type builtinFingerprintRule struct {
	name       string
	field      string
	matchType  string
	pattern    string
	technology string
	priority   int
}

// The starter pack is intentionally authored for Suncrow (webserver/title/path
// signals only, no copied rule bodies) and published under CC0-1.0 so operators
// can inspect, fork, or replace it. Larger third-party packs are imported with
// their own source/license metadata instead of being vendored here.
var builtinFingerprintRules = []builtinFingerprintRule{
	// Web servers and edge proxies.
	{"server-nginx", "webserver", "contains", "nginx", "Nginx", 200},
	{"server-openresty", "webserver", "contains", "openresty", "OpenResty", 205},
	{"server-apache", "webserver", "contains", "apache", "Apache HTTP Server", 200},
	{"server-tengine", "webserver", "contains", "tengine", "Tengine", 205},
	{"server-iis", "webserver", "contains", "microsoft-iis", "Microsoft IIS", 200},
	{"server-httpapi", "webserver", "contains", "microsoft-httpapi", "Microsoft HTTPAPI", 195},
	{"server-caddy", "webserver", "contains", "caddy", "Caddy", 190},
	{"server-litespeed", "webserver", "contains", "litespeed", "LiteSpeed", 190},
	{"server-lighttpd", "webserver", "contains", "lighttpd", "lighttpd", 185},
	{"server-tomcat", "webserver", "contains", "coyote", "Apache Tomcat", 190},
	{"server-jetty", "webserver", "contains", "jetty", "Eclipse Jetty", 185},
	{"server-undertow", "webserver", "contains", "undertow", "Undertow", 185},
	{"server-kestrel", "webserver", "contains", "kestrel", "Kestrel", 185},
	{"server-gunicorn", "webserver", "contains", "gunicorn", "Gunicorn", 180},
	{"server-uvicorn", "webserver", "contains", "uvicorn", "Uvicorn", 180},
	{"server-werkzeug", "webserver", "contains", "werkzeug", "Werkzeug", 180},
	{"server-waitress", "webserver", "contains", "waitress", "Waitress", 175},
	{"server-cowboy", "webserver", "contains", "cowboy", "Cowboy", 170},
	{"server-envoy", "webserver", "contains", "envoy", "Envoy", 175},
	{"server-varnish", "webserver", "contains", "varnish", "Varnish", 170},
	{"server-squid", "webserver", "contains", "squid", "Squid", 165},
	{"server-haproxy", "webserver", "contains", "haproxy", "HAProxy", 170},
	{"server-h2o", "webserver", "contains", "h2o", "H2O", 160},
	{"server-cherokee", "webserver", "contains", "cherokee", "Cherokee", 160},
	{"server-yaws", "webserver", "contains", "yaws", "Yaws", 155},
	{"edge-cloudflare", "webserver", "contains", "cloudflare", "Cloudflare", 210},
	{"edge-akamai", "webserver", "contains", "akamaighost", "Akamai", 210},
	{"edge-fastly", "webserver", "contains", "fastly", "Fastly", 205},
	{"edge-cloudfront", "webserver", "contains", "cloudfront", "Amazon CloudFront", 205},
	{"edge-imperva", "webserver", "contains", "imperva", "Imperva", 205},
	{"edge-sucuri", "webserver", "contains", "sucuri", "Sucuri", 200},

	// Developer, CI and infrastructure consoles.
	{"app-grafana", "title", "contains", "grafana", "Grafana", 220},
	{"app-kibana", "title", "contains", "kibana", "Kibana", 220},
	{"app-opensearch", "title", "contains", "opensearch", "OpenSearch", 215},
	{"app-elastic", "title", "contains", "elastic", "Elastic", 210},
	{"app-jenkins", "title", "contains", "jenkins", "Jenkins", 220},
	{"app-gitlab", "title", "contains", "gitlab", "GitLab", 220},
	{"app-github-enterprise", "title", "contains", "github enterprise", "GitHub Enterprise", 220},
	{"app-jira", "title", "contains", "jira", "Atlassian Jira", 215},
	{"app-confluence", "title", "contains", "confluence", "Atlassian Confluence", 215},
	{"app-bitbucket", "title", "contains", "bitbucket", "Atlassian Bitbucket", 215},
	{"app-sonarqube", "title", "contains", "sonarqube", "SonarQube", 215},
	{"app-nexus", "title", "contains", "nexus repository", "Sonatype Nexus", 215},
	{"app-artifactory", "title", "contains", "artifactory", "JFrog Artifactory", 215},
	{"app-harbor", "title", "contains", "harbor", "Harbor", 210},
	{"app-portainer", "title", "contains", "portainer", "Portainer", 210},
	{"app-rancher", "title", "contains", "rancher", "Rancher", 210},
	{"app-kubernetes-dashboard", "title", "contains", "kubernetes dashboard", "Kubernetes Dashboard", 215},
	{"app-prometheus", "title", "contains", "prometheus", "Prometheus", 210},
	{"app-alertmanager", "title", "contains", "alertmanager", "Alertmanager", 205},
	{"app-zabbix", "title", "contains", "zabbix", "Zabbix", 210},
	{"app-nagios", "title", "contains", "nagios", "Nagios", 205},
	{"app-icinga", "title", "contains", "icinga", "Icinga", 205},
	{"app-cacti", "title", "contains", "cacti", "Cacti", 200},
	{"app-grafana-explore", "title", "contains", "explore - grafana", "Grafana", 218},
	{"app-argo-cd", "title", "contains", "argo cd", "Argo CD", 210},
	{"app-argo-workflows", "title", "contains", "argo workflows", "Argo Workflows", 210},
	{"app-kiali", "title", "contains", "kiali", "Kiali", 205},
	{"app-jaeger", "title", "contains", "jaeger", "Jaeger", 200},
	{"app-zipkin", "title", "contains", "zipkin", "Zipkin", 200},
	{"app-consul", "title", "contains", "consul", "HashiCorp Consul", 205},
	{"app-vault", "title", "contains", "vault", "HashiCorp Vault", 205},
	{"app-nomad", "title", "contains", "nomad", "HashiCorp Nomad", 205},
	{"app-nacos", "title", "contains", "nacos", "Alibaba Nacos", 210},
	{"app-apollo", "title", "contains", "apollo config", "Apollo Config", 205},
	{"app-sentinel", "title", "contains", "sentinel dashboard", "Sentinel", 205},
	{"app-skywalking", "title", "contains", "skywalking", "SkyWalking", 205},
	{"app-xxl-job", "title", "contains", "xxl-job", "XXL-JOB", 205},
	{"app-dolphinscheduler", "title", "contains", "dolphinscheduler", "DolphinScheduler", 205},
	{"app-airflow", "title", "contains", "airflow", "Apache Airflow", 210},
	{"app-superset", "title", "contains", "superset", "Apache Superset", 205},
	{"app-metabase", "title", "contains", "metabase", "Metabase", 205},
	{"app-redash", "title", "contains", "redash", "Redash", 200},
	{"app-jupyter", "title", "contains", "jupyter", "Jupyter", 205},
	{"app-tensorboard", "title", "contains", "tensorboard", "TensorBoard", 200},
	{"app-mlflow", "title", "contains", "mlflow", "MLflow", 200},
	{"app-kubeflow", "title", "contains", "kubeflow", "Kubeflow", 200},
	{"app-rabbitmq", "title", "contains", "rabbitmq", "RabbitMQ", 210},
	{"app-activemq", "title", "contains", "activemq", "ActiveMQ", 205},
	{"app-rocketmq", "title", "contains", "rocketmq", "RocketMQ", 205},
	{"app-minio", "title", "contains", "minio", "MinIO", 210},
	{"app-ceph", "title", "contains", "ceph", "Ceph", 200},

	// Database and search consoles.
	{"app-phpmyadmin", "title", "contains", "phpmyadmin", "phpMyAdmin", 215},
	{"app-adminer", "title", "contains", "adminer", "Adminer", 210},
	{"app-pgadmin", "title", "contains", "pgadmin", "pgAdmin", 210},
	{"app-solr", "title", "contains", "solr", "Apache Solr", 205},
	{"app-druid", "title", "contains", "druid", "Apache Druid", 205},
	{"app-zeppelin", "title", "contains", "zeppelin", "Apache Zeppelin", 200},
	{"app-hue", "title", "contains", "hue", "Apache Hue", 190},
	{"app-flink", "title", "contains", "flink", "Apache Flink", 205},
	{"app-spark", "title", "contains", "spark master", "Apache Spark", 205},
	{"app-storm", "title", "contains", "storm ui", "Apache Storm", 200},
	{"app-nifi", "title", "contains", "nifi", "Apache NiFi", 200},
	{"app-kylin", "title", "contains", "kylin", "Apache Kylin", 195},

	// CMS, portals and collaboration.
	{"app-wordpress", "title", "contains", "wordpress", "WordPress", 210},
	{"app-drupal", "title", "contains", "drupal", "Drupal", 205},
	{"app-joomla", "title", "contains", "joomla", "Joomla", 205},
	{"app-magento", "title", "contains", "magento", "Magento", 205},
	{"app-shopware", "title", "contains", "shopware", "Shopware", 200},
	{"app-prestashop", "title", "contains", "prestashop", "PrestaShop", 200},
	{"app-opencart", "title", "contains", "opencart", "OpenCart", 200},
	{"app-discuz", "title", "contains", "discuz", "Discuz!", 205},
	{"app-phpbb", "title", "contains", "phpbb", "phpBB", 200},
	{"app-vbulletin", "title", "contains", "vbulletin", "vBulletin", 200},
	{"app-xenforo", "title", "contains", "xenforo", "XenForo", 200},
	{"app-ghost", "title", "contains", "ghost", "Ghost", 190},
	{"app-typecho", "title", "contains", "typecho", "Typecho", 195},
	{"app-zblog", "title", "contains", "z-blog", "Z-Blog", 195},
	{"app-dedecms", "title", "contains", "dedecms", "DedeCMS", 200},
	{"app-phpcms", "title", "contains", "phpcms", "PHPCMS", 200},
	{"app-empirecms", "title", "contains", "empirecms", "EmpireCMS", 200},
	{"app-pbootcms", "title", "contains", "pbootcms", "PbootCMS", 200},
	{"app-nextcloud", "title", "contains", "nextcloud", "Nextcloud", 205},
	{"app-owncloud", "title", "contains", "owncloud", "ownCloud", 205},
	{"app-roundcube", "title", "contains", "roundcube", "Roundcube", 200},
	{"app-zimbra", "title", "contains", "zimbra", "Zimbra", 205},
	{"app-sogo", "title", "contains", "sogo", "SOGo", 195},

	// Host, network and security appliances.
	{"app-webmin", "title", "contains", "webmin", "Webmin", 210},
	{"app-cpanel", "title", "contains", "cpanel", "cPanel", 205},
	{"app-plesk", "title", "contains", "plesk", "Plesk", 205},
	{"app-directadmin", "title", "contains", "directadmin", "DirectAdmin", 200},
	{"app-cockpit", "title", "contains", "cockpit", "Cockpit", 200},
	{"app-synology", "title", "contains", "synology", "Synology DSM", 210},
	{"app-qnap", "title", "contains", "qnap", "QNAP", 205},
	{"app-truenas", "title", "contains", "truenas", "TrueNAS", 205},
	{"app-openwrt", "title", "contains", "openwrt", "OpenWrt", 210},
	{"app-luci", "title", "contains", "luci", "OpenWrt LuCI", 208},
	{"app-pfsense", "title", "contains", "pfsense", "pfSense", 210},
	{"app-opnsense", "title", "contains", "opnsense", "OPNsense", 210},
	{"app-unifi", "title", "contains", "unifi", "Ubiquiti UniFi", 205},
	{"app-mikrotik", "title", "contains", "mikrotik", "MikroTik RouterOS", 210},
	{"app-fortigate", "title", "contains", "fortigate", "Fortinet FortiGate", 215},
	{"app-fortiweb", "title", "contains", "fortiweb", "Fortinet FortiWeb", 215},
	{"app-paloalto", "title", "contains", "palo alto", "Palo Alto Networks", 215},
	{"app-cisco", "title", "contains", "cisco", "Cisco", 205},
	{"app-h3c", "title", "contains", "h3c", "H3C", 205},
	{"app-huawei", "title", "contains", "huawei", "Huawei", 205},
	{"app-ruijie", "title", "contains", "ruijie", "Ruijie", 200},
	{"app-hikvision", "title", "contains", "hikvision", "Hikvision", 210},
	{"app-dahua", "title", "contains", "dahua", "Dahua", 205},
	{"app-uniview", "title", "contains", "uniview", "Uniview", 200},
	{"app-vmware-vsphere", "title", "contains", "vsphere", "VMware vSphere", 215},
	{"app-vmware-esxi", "title", "contains", "vmware esxi", "VMware ESXi", 215},
	{"app-citrix", "title", "contains", "citrix", "Citrix", 210},
	{"app-f5", "title", "contains", "big-ip", "F5 BIG-IP", 210},
	{"app-pulse", "title", "contains", "pulse secure", "Pulse Secure", 205},
	{"app-sonicwall", "title", "contains", "sonicwall", "SonicWall", 205},
	{"app-sophos", "title", "contains", "sophos", "Sophos", 205},
	{"app-checkpoint", "title", "contains", "check point", "Check Point", 205},
	{"app-sangfor", "title", "contains", "sangfor", "Sangfor", 205},
	{"app-wazuh", "title", "contains", "wazuh", "Wazuh", 205},
	{"app-graylog", "title", "contains", "graylog", "Graylog", 205},
	{"app-splunk", "title", "contains", "splunk", "Splunk", 210},
	{"app-misp", "title", "contains", "misp", "MISP", 200},
	{"app-thehive", "title", "contains", "thehive", "TheHive", 200},
	{"app-nessus", "title", "contains", "nessus", "Tenable Nessus", 210},
	{"app-openvas", "title", "contains", "openvas", "OpenVAS", 205},
	{"app-greenbone", "title", "contains", "greenbone", "Greenbone", 205},

	// Management surfaces and well-known app paths.
	{"path-wordpress-admin", "url", "contains", "/wp-admin", "WordPress", 190},
	{"path-wordpress-login", "url", "contains", "/wp-login.php", "WordPress", 190},
	{"path-joomla-admin", "url", "contains", "/administrator", "Joomla", 180},
	{"path-phpmyadmin", "url", "contains", "/phpmyadmin", "phpMyAdmin", 190},
	{"path-pma", "url", "contains", "/pma/", "phpMyAdmin", 185},
	{"path-adminer", "url", "contains", "/adminer.php", "Adminer", 185},
	{"path-actuator", "url", "contains", "/actuator", "Spring Boot Actuator", 195},
	{"path-swagger", "url", "contains", "/swagger-ui", "Swagger UI", 195},
	{"path-apidocs", "url", "contains", "/v2/api-docs", "Swagger UI", 190},
	{"path-api-docs", "url", "contains", "/api-docs", "OpenAPI UI", 185},
	{"path-graphql", "url", "contains", "/graphql", "GraphQL", 185},
	{"path-git-config", "url", "contains", "/.git/config", "Exposed Git repository", 205},
	{"path-env", "url", "contains", "/.env", "Exposed dotenv", 205},
	{"path-server-status", "url", "contains", "/server-status", "Apache mod_status", 195},
	{"path-jenkins", "url", "contains", "/jenkins", "Jenkins", 190},
	{"path-grafana", "url", "contains", "/grafana", "Grafana", 190},
	{"path-kibana", "url", "contains", "/kibana", "Kibana", 190},
	{"path-nacos", "url", "contains", "/nacos", "Alibaba Nacos", 195},
	{"path-druid", "url", "contains", "/druid/index.html", "Apache Druid", 195},
	{"path-solr", "url", "contains", "/solr/", "Apache Solr", 190},
	{"path-tomcat-manager", "url", "contains", "/manager/html", "Apache Tomcat Manager", 200},
	{"path-weblogic-console", "url", "contains", "/console/login", "Oracle WebLogic", 200},
	{"path-luci", "url", "contains", "/cgi-bin/luci", "OpenWrt LuCI", 195},
	{"path-fortinet-login", "url", "contains", "/remote/login", "Fortinet", 195},
	{"path-pulse", "url", "contains", "/dana-na/", "Pulse Secure", 195},
	{"path-cisco-vpn", "url", "contains", "/+cscoe+/", "Cisco VPN", 195},
	{"path-paloalto", "url", "contains", "/global-protect/", "Palo Alto GlobalProtect", 195},
}

// seedBuiltinWebFingerprints inserts the starter pack once per pack version.
func (d *DB) seedBuiltinWebFingerprints() error {
	if v, _, _ := d.GetSetting("web_fingerprint_builtin_version"); v == builtinFingerprintVersion {
		return nil
	}
	for _, r := range builtinFingerprintRules {
		name := "builtin/" + r.name
		priority := r.priority
		if priority <= 0 {
			priority = 100
		}
		if _, err := d.Exec(`
INSERT INTO web_fingerprint_rules(name, field, match_type, pattern, technology, enabled, priority,
                                  source, source_url, license, package, package_version)
SELECT $1,$2,$3,$4,$5,true,$6,'suncrow-builtin','https://github.com/LCUstiEcho/Suncrow','CC0-1.0','suncrow-starter',$7
WHERE NOT EXISTS (
    SELECT 1 FROM web_fingerprint_rules WHERE name=$1 AND source='suncrow-builtin'
)`,
			name, r.field, r.matchType, r.pattern, r.technology, priority,
			builtinFingerprintVersion); err != nil {
			return fmt.Errorf("fingerprint %s: %w", strings.TrimSpace(name), err)
		}
	}
	return d.SetSetting("web_fingerprint_builtin_version", builtinFingerprintVersion)
}
