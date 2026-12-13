package db

import (
	"fmt"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

type fingerprintQualitySample struct {
	name     string
	asset    *ingest.Asset
	expected []string
	allowed  []string
}

type fingerprintQualityMetrics struct {
	Rules                int     `json:"rules"`
	AnchorCoverage       float64 `json:"anchor_coverage"`
	PositiveSamples      int     `json:"positive_samples"`
	PositiveHits         int     `json:"positive_hits"`
	Recall               float64 `json:"recall"`
	BenignSamples        int     `json:"benign_samples"`
	FalsePositiveSamples int     `json:"false_positive_samples"`
	FalsePositiveLabels  int     `json:"false_positive_labels"`
	FalsePositiveRate    float64 `json:"false_positive_rate"`
	Precision            float64 `json:"precision"`
}

// TestBundledFingerprintPackQualityGate is the release gate for the imported
// fingerprint corpus. Synthetic recall is covered separately; this test uses
// independently authored positive pages for common products and content-only
// benign pages that contain no product signatures. The latter deliberately
// includes common words such as "Jenkins" and "WordPress" to catch broad rules
// that label an article or comparison page as an installed product.
func TestBundledFingerprintPackQualityGate(t *testing.T) {
	rules := bundledFingerprintRules(t)

	positives := []fingerprintQualitySample{
		{
			name: "nginx",
			asset: &ingest.Asset{
				Type: "service", URL: "https://nginx.example/",
				PageTitle:           "Welcome to nginx!",
				ResponseHeaders:     map[string][]string{"Server": {"nginx/1.24.0"}},
				ResponseBodyPreview: "<html><body><h1>Welcome to nginx!</h1></body></html>",
			},
			expected: []string{"Nginx"},
		},
		{
			name: "jenkins",
			asset: &ingest.Asset{
				Type: "service", URL: "https://jenkins.example/",
				PageTitle:       "Dashboard [Jenkins]",
				ResponseHeaders: map[string][]string{"X-Jenkins": {"2.440"}},
			},
			expected: []string{"Jenkins"},
		},
		{
			name: "gitlab",
			asset: &ingest.Asset{
				Type: "service", URL: "https://gitlab.example/",
				PageTitle:       "Sign in · GitLab",
				ResponseHeaders: map[string][]string{"Set-Cookie": {"_gitlab_session=fixture; Path=/; HttpOnly"}},
			},
			expected: []string{"GitLab"},
		},
		{
			name: "phpmyadmin",
			asset: &ingest.Asset{
				Type: "service", URL: "https://pma.example/",
				PageTitle:       "phpMyAdmin",
				ResponseHeaders: map[string][]string{"Set-Cookie": {"phpmyadmin=fixture; Path=/"}},
			},
			expected: []string{"phpMyAdmin"},
		},
		{
			name: "wordpress",
			asset: &ingest.Asset{
				Type: "service", URL: "https://blog.example/",
				PageTitle:           "Example blog",
				ResponseHeaders:     map[string][]string{"X-Pingback": {"https://blog.example/xmlrpc.php"}},
				ResponseBodyPreview: `<html><head><link rel="stylesheet" href="/wp-includes/css/dashicons.min.css"></head></html>`,
			},
			expected: []string{"WordPress"},
		},
		{
			name: "confluence",
			asset: &ingest.Asset{
				Type: "service", URL: "https://wiki.example/",
				ResponseHeaders: map[string][]string{"X-Confluence-Request-Time": {"42"}},
			},
			expected: []string{"ATLASSIAN-Confluence"},
		},
		{
			name: "jira",
			asset: &ingest.Asset{
				Type: "service", URL: "https://jira.example/",
				ResponseBodyPreview: `<script>window.JIRA = {jira.webresources: []};</script>`,
			},
			expected: []string{"ATLASSIAN-JIRA"},
		},
		{
			name: "tomcat",
			asset: &ingest.Asset{
				Type: "service", URL: "https://tomcat.example/",
				PageTitle:           "Apache Tomcat/10.1",
				ResponseHeaders:     map[string][]string{"Server": {"Apache-Coyote/1.1"}},
				ResponseBodyPreview: `<html><head><link href="tomcat.css" rel="stylesheet"></head><body><h3>Apache Tomcat</h3></body></html>`,
			},
			expected: []string{"Apache-Tomcat"},
		},
		{
			name: "thinkphp",
			asset: &ingest.Asset{
				Type: "service", URL: "https://thinkphp.example/",
				PageTitle:       "ThinkPHP",
				ResponseHeaders: map[string][]string{"X-Powered-By": {"ThinkPHP"}},
			},
			expected: []string{"ThinkPHP"},
		},
		{
			name: "spring-boot",
			asset: &ingest.Asset{
				Type: "service", URL: "https://spring.example/",
				PageTitle:           "Whitelabel Error Page",
				ResponseHeaders:     map[string][]string{"Server": {"Netty@SpringBoot"}},
				ResponseBodyPreview: "There was an unexpected error (type=Not Found, status=404).",
			},
			expected: []string{"vmware-SpringBoot-Framework"},
		},
		{
			name: "kibana",
			asset: &ingest.Asset{
				Type: "service", URL: "https://kibana.example/",
				PageTitle: "Kibana",
			},
			expected: []string{"Kibana"},
		},
		{
			name: "rabbitmq",
			asset: &ingest.Asset{
				Type: "service", URL: "https://rabbit.example/",
				PageTitle:       "RabbitMQ Management",
				ResponseHeaders: map[string][]string{"Server": {"RabbitMQ"}},
			},
			expected: []string{"RabbitMQ"},
		},
		{
			name: "gogs",
			asset: &ingest.Asset{
				Type: "service", URL: "https://gogs.example/",
				ResponseHeaders:     map[string][]string{"Set-Cookie": {"i_like_gogits=fixture; Path=/"}},
				ResponseBodyPreview: `<meta content="Gogs" name="author">`,
			},
			expected: []string{"Gogs"},
		},
		{
			name: "harbor",
			asset: &ingest.Asset{
				Type: "service", URL: "https://harbor.example/",
				PageTitle:           "Harbor",
				ResponseBodyPreview: `<script>window.harbor = {harbor.app: "registry"};</script>`,
			},
			expected: []string{"HARBOR"},
		},
		{
			name: "minio",
			asset: &ingest.Asset{
				Type: "service", URL: "https://minio.example/",
				PageTitle:           "Minio Browser",
				ResponseBodyPreview: `<link href="/minio/loader.css" rel="stylesheet">`,
			},
			expected: []string{"MINIO-Browser"},
		},
		{
			name: "jupyter",
			asset: &ingest.Asset{
				Type: "service", URL: "https://jupyter.example/",
				PageTitle:           "Jupyter Notebook",
				ResponseBodyPreview: `<div id="ipython-main-app" class="container"><div id="ipython_notebook" class="nav navbar-brand"></div></div>`,
			},
			expected: []string{"Jupyter-Notebook"},
		},
		{
			name: "portainer",
			asset: &ingest.Asset{
				Type: "service", URL: "https://portainer.example/",
				PageTitle:           "Portainer",
				ResponseBodyPreview: `<link href="ico/safari-pinned-tab.svg" rel="mask-icon">`,
			},
			expected: []string{"portainer"},
		},
		{
			name: "openwrt",
			asset: &ingest.Asset{
				Type: "service", URL: "https://router.example/",
				PageTitle: "OpenWrt Administrative Console",
			},
			expected: []string{"OpenWrt"},
		},
		{
			name: "laravel",
			asset: &ingest.Asset{
				Type: "service", URL: "https://laravel.example/",
				ResponseHeaders: map[string][]string{"Set-Cookie": {"laravel_session=fixture; Path=/; HttpOnly"}},
			},
			expected: []string{"Laravel-Framework"},
		},
		{
			name: "drupal",
			asset: &ingest.Asset{
				Type: "service", URL: "https://drupal.example/",
				ResponseHeaders: map[string][]string{"X-Generator": {"Drupal 10"}},
			},
			expected: []string{"Drupal"},
		},
		{
			name: "joomla",
			asset: &ingest.Asset{
				Type: "service", URL: "https://joomla.example/",
				ResponseBodyPreview: `<meta content="Joomla! 5" name="generator"><script src="/media/system/js/core.js"></script>`,
			},
			expected: []string{"Joomla"},
		},
		{
			name: "discuz",
			asset: &ingest.Asset{
				Type: "service", URL: "https://forum.example/",
				ResponseBodyPreview: `<meta content="Discuz! X3.5" name="generator"><a href="/forum.php?mod=index">Forum</a>`,
			},
			expected: []string{"Discuz"},
		},
		{
			name: "roundcube",
			asset: &ingest.Asset{
				Type: "service", URL: "https://mail.example/",
				ResponseHeaders: map[string][]string{"Set-Cookie": {"roundcube_sessid=fixture; Path=/"}},
			},
			expected: []string{"Roundcube"},
		},
		{
			name: "gitbucket",
			asset: &ingest.Asset{
				Type: "service", URL: "https://gitbucket.example/",
				ResponseHeaders: map[string][]string{"Server": {"GitBucket"}},
			},
			expected: []string{"GitBucket"},
		},
		{
			name: "swagger",
			asset: &ingest.Asset{
				Type: "service", URL: "https://api.example/docs",
				PageTitle:           "Swagger UI",
				ResponseBodyPreview: `<link href="/swagger-ui.css" rel="stylesheet"><script src="/swagger-ui.js"></script>`,
			},
			expected: []string{"Swagger"},
		},
		{
			name: "kubernetes-dashboard",
			asset: &ingest.Asset{
				Type: "service", URL: "https://k8s.example/",
				PageTitle: "Kubernetes Dashboard",
			},
			expected: []string{"kubernetes"},
		},
		{
			name: "showdoc",
			asset: &ingest.Asset{
				Type: "service", URL: "https://docs.example/",
				PageTitle: "ShowDoc",
			},
			expected: []string{"ShowDoc"},
		},
		{
			name: "yapi",
			asset: &ingest.Asset{
				Type:                "service",
				URL:                 "https://yapi.example/",
				ResponseBodyPreview: `<meta content="YApi" name="description"><div id="yapi" style="height: 100%;"></div>`,
			},
			expected: []string{"YAPI"},
		},
		{
			name: "websphere",
			asset: &ingest.Asset{
				Type: "service", URL: "https://was.example/",
				PageTitle:       "IBM WebSphere Application Server",
				ResponseHeaders: map[string][]string{"Server": {"WebSphere Application Server/9.0"}},
			},
			expected: []string{"WebSphere-App-Server"},
		},
		{
			name: "zimbra",
			asset: &ingest.Asset{
				Type: "service", URL: "https://mail.example/",
				PageTitle:       "Zimbra Web Client",
				ResponseHeaders: map[string][]string{"Set-Cookie": {"zm_test=fixture; Path=/"}},
			},
			expected: []string{"Zimbra-mail system"},
		},
	}

	benign := []fingerprintQualitySample{
		{name: "static-welcome", asset: benignAsset("Welcome", `<html><body><h1>Welcome</h1><p>Hello world.</p></body></html>`)},
		{name: "marketing", asset: benignAsset("Product overview", `<html><body><h1>Build faster</h1><p>Our platform helps teams ship software.</p></body></html>`)},
		{name: "article-wordpress", asset: benignAsset("Choosing a CMS", `<html><body><p>WordPress, Drupal and Joomla are popular content management systems.</p></body></html>`)},
		{name: "article-jenkins", asset: benignAsset("CI/CD comparison", `<html><body><p>Jenkins, GitLab CI and GitHub Actions all support pipelines.</p></body></html>`)},
		{name: "article-observability", asset: benignAsset("Observability tools", `<html><body><p>Grafana, Kibana and Prometheus are often used together.</p></body></html>`)},
		{name: "api-documentation", asset: benignAsset("API documentation", `<html><body><h1>REST API</h1><pre>GET /v1/items</pre></body></html>`)},
		{name: "generic-login", asset: benignAsset("Sign in", `<html><body><form><input name="username"><input name="password" type="password"></form></body></html>`)},
		{name: "generic-dashboard", asset: benignAsset("Dashboard", `<html><body><div id="app"></div><script src="/static/app.js"></script></body></html>`)},
		{name: "directory-index", asset: benignAsset("Index of /files", `<html><body><h1>Index of /files</h1><a href="../">Parent directory</a></body></html>`)},
		{name: "health-json", asset: benignAsset("Service health", `{"status":"ok","uptime":42}`)},
		{name: "contact", asset: benignAsset("Contact us", `<html><body><h1>Contact</h1><p>Send an email to our team.</p></body></html>`)},
		{name: "news", asset: benignAsset("Company news", `<html><body><article><h2>Release notes</h2><p>We published a new version.</p></article></body></html>`)},
		{name: "spa", asset: benignAsset("Application", `<html><body><div id="root"></div><script src="/assets/main.1234.js"></script></body></html>`)},
		{name: "docs", asset: benignAsset("Developer guide", `<html><body><h1>Developer guide</h1><p>Install the SDK and call the API.</p></body></html>`)},
		{name: "search", asset: benignAsset("Search", `<html><body><form action="/search"><input name="q"></form></body></html>`)},
		{name: "privacy", asset: benignAsset("Privacy policy", `<html><body><p>This policy describes how we process personal data.</p></body></html>`)},
		{name: "status", asset: benignAsset("System status", `<html><body><p>All systems operational.</p></body></html>`)},
		{name: "blog-technology-tags", asset: benignAsset("Engineering notes", `<html><body><h2>Our stack</h2><p>We use Nginx, PostgreSQL and Redis.</p></body></html>`)},
		{name: "error-page", asset: benignAsset("Something went wrong", `<html><body><h1>Something went wrong</h1><p>Please try again later.</p></body></html>`)},
		{name: "empty-shell", asset: benignAsset("", `<html><body></body></html>`)},
		{name: "pricing", asset: benignAsset("Pricing", `<html><body><h1>Plans</h1><p>Choose a plan for your team.</p></body></html>`)},
		{name: "careers", asset: benignAsset("Careers", `<html><body><h1>Join our team</h1><p>See open roles.</p></body></html>`)},
		{name: "faq", asset: benignAsset("Frequently asked questions", `<html><body><h2>How does it work?</h2><p>Read the answer below.</p></body></html>`)},
		{name: "api-reference", asset: benignAsset("API reference", `<html><body><h1>Endpoints</h1><code>POST /v1/jobs</code></body></html>`)},
		{name: "shop", asset: benignAsset("Store", `<html><body><article><h2>Running shoes</h2><p>Free shipping.</p></article></body></html>`)},
		{name: "calendar", asset: benignAsset("Calendar", `<html><body><div class="calendar"><p>No events today.</p></div></body></html>`)},
		{name: "upload", asset: benignAsset("Upload files", `<html><body><form enctype="multipart/form-data"><input type="file" name="file"></form></body></html>`)},
		{name: "not-found", asset: benignAsset("Page not found", `<html><body><h1>404</h1><p>The requested page does not exist.</p></body></html>`)},
		{name: "release-notes", asset: benignAsset("Release notes", `<html><body><ul><li>Improved performance.</li><li>Fixed a bug.</li></ul></body></html>`)},
		{name: "style-guide", asset: benignAsset("Brand style guide", `<html><body><h1>Colors and typography</h1></body></html>`)},
	}

	metrics := fingerprintQualityMetrics{Rules: len(rules)}
	anchored := 0
	for _, rule := range rules {
		if len(rule.Anchors) > 0 {
			anchored++
		}
	}
	metrics.AnchorCoverage = ratio(anchored, len(rules))
	metrics.PositiveSamples = len(positives)
	metrics.BenignSamples = len(benign)

	for _, sample := range positives {
		matches := matchWebFingerprintExpressionRules(rules, sample.asset)
		hit := false
		for _, expected := range sample.expected {
			if containsFingerprintTechnology(matches, expected) {
				hit = true
				break
			}
		}
		if hit {
			metrics.PositiveHits++
		} else {
			t.Logf("positive %s missed: expected=%v got=%v", sample.name, sample.expected, matches)
		}
	}
	metrics.Recall = ratio(metrics.PositiveHits, metrics.PositiveSamples)

	falsePositiveLabels := map[string]bool{}
	for _, sample := range benign {
		matches := matchWebFingerprintExpressionRules(rules, sample.asset)
		unexpected := unexpectedFingerprintTechnologies(matches, sample.allowed)
		if len(unexpected) == 0 {
			continue
		}
		metrics.FalsePositiveSamples++
		for _, tech := range unexpected {
			falsePositiveLabels[strings.ToLower(tech)] = true
		}
		t.Logf("benign %s false positives: %v", sample.name, unexpected)
	}
	metrics.FalsePositiveLabels = len(falsePositiveLabels)
	metrics.FalsePositiveRate = ratio(metrics.FalsePositiveSamples, metrics.BenignSamples)
	metrics.Precision = ratio(metrics.PositiveHits, metrics.PositiveHits+metrics.FalsePositiveLabels)

	t.Logf("fingerprint quality: %s", formatFingerprintQualityMetrics(metrics))

	if metrics.PositiveSamples < 30 || metrics.BenignSamples < 30 {
		t.Fatalf("quality corpus is too small: positives=%d benign=%d", metrics.PositiveSamples, metrics.BenignSamples)
	}
	if metrics.Recall < 0.95 {
		t.Fatalf("positive recall %.3f is below 0.950", metrics.Recall)
	}
	if metrics.FalsePositiveRate > 0.05 {
		t.Fatalf("benign false-positive rate %.3f is above 0.050: %v", metrics.FalsePositiveRate, falsePositiveLabels)
	}
	if metrics.Precision < 0.95 {
		t.Fatalf("precision %.3f is below 0.950: %v", metrics.Precision, falsePositiveLabels)
	}
	if metrics.AnchorCoverage < 0.99 {
		t.Fatalf("anchor coverage %.4f is below 0.9900", metrics.AnchorCoverage)
	}
}

func benignAsset(title, body string) *ingest.Asset {
	return &ingest.Asset{
		Type:                "service",
		URL:                 "https://benign.example/",
		PageTitle:           title,
		ResponseHeaders:     map[string][]string{"Content-Type": {"text/html; charset=utf-8"}},
		ResponseBodyPreview: body,
	}
}

func containsFingerprintTechnology(matches []string, want string) bool {
	for _, match := range matches {
		if strings.EqualFold(strings.TrimSpace(match), strings.TrimSpace(want)) {
			return true
		}
	}
	return false
}

func unexpectedFingerprintTechnologies(matches, allowed []string) []string {
	out := []string{}
	for _, match := range matches {
		ok := false
		for _, allowedTech := range allowed {
			if strings.EqualFold(strings.TrimSpace(match), strings.TrimSpace(allowedTech)) {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, match)
		}
	}
	return out
}

func ratio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}

func formatFingerprintQualityMetrics(metrics fingerprintQualityMetrics) string {
	return fmt.Sprintf(
		"rules=%d anchor_coverage=%.4f positive=%d/%d recall=%.4f benign_fp=%d/%d labels=%d fpr=%.4f precision=%.4f",
		metrics.Rules, metrics.AnchorCoverage, metrics.PositiveHits, metrics.PositiveSamples,
		metrics.Recall, metrics.FalsePositiveSamples, metrics.BenignSamples,
		metrics.FalsePositiveLabels, metrics.FalsePositiveRate, metrics.Precision,
	)
}
