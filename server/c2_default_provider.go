package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	defaultC2ProviderActor        = "system:c2-default-bootstrap"
	defaultC2ProviderName         = "Local Sliver"
	defaultC2ProviderPollInterval = 5 * time.Second
	maxDefaultC2OperatorFileBytes = 512 << 10
)

type sliverOperatorConfig struct {
	Operator      string `json:"operator"`
	LHost         string `json:"lhost"`
	LPort         int    `json:"lport"`
	Token         string `json:"token"`
	CACertificate string `json:"ca_certificate"`
	Certificate   string `json:"certificate"`
	PrivateKey    string `json:"private_key"`
}

type defaultC2ProviderConfig struct {
	FilePath  string
	Name      string
	Endpoint  string
	CompanyID int64
}

type defaultC2ProviderSeed struct {
	Endpoint   string
	Credential json.RawMessage
}

func defaultC2ProviderConfigFromEnv() (defaultC2ProviderConfig, error) {
	cfg := defaultC2ProviderConfig{
		FilePath: strings.TrimSpace(os.Getenv("SUNCROW_C2_DEFAULT_PROVIDER_FILE")),
		Name:     strings.TrimSpace(os.Getenv("SUNCROW_C2_DEFAULT_PROVIDER_NAME")),
		Endpoint: strings.TrimSpace(os.Getenv("SUNCROW_C2_DEFAULT_PROVIDER_ENDPOINT")),
	}
	if cfg.FilePath == "" {
		return cfg, nil
	}
	if cfg.Name == "" {
		cfg.Name = defaultC2ProviderName
	}
	if raw := strings.TrimSpace(os.Getenv("SUNCROW_C2_DEFAULT_COMPANY_ID")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return cfg, fmt.Errorf("invalid SUNCROW_C2_DEFAULT_COMPANY_ID %q", raw)
		}
		cfg.CompanyID = id
	}
	return cfg, nil
}

func loadDefaultC2ProviderSeed(path, endpointOverride string) (*defaultC2ProviderSeed, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("operator file %s is a directory", path)
	}
	if info.Size() <= 0 || info.Size() > maxDefaultC2OperatorFileBytes {
		return nil, fmt.Errorf("operator file size %d is outside 1..%d bytes", info.Size(), maxDefaultC2OperatorFileBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var operator sliverOperatorConfig
	if err := json.Unmarshal(raw, &operator); err != nil {
		return nil, errors.New("operator file is not valid JSON")
	}
	token := strings.TrimSpace(operator.Token)
	cert := strings.TrimSpace(operator.Certificate)
	key := strings.TrimSpace(operator.PrivateKey)
	ca := strings.TrimSpace(operator.CACertificate)
	if token == "" || cert == "" || key == "" || ca == "" {
		return nil, errors.New("operator file requires certificate, private_key, ca_certificate and token")
	}
	endpoint := strings.TrimSpace(endpointOverride)
	if endpoint == "" {
		host := strings.TrimSpace(operator.LHost)
		if host == "" {
			return nil, errors.New("operator file has no lhost and SUNCROW_C2_DEFAULT_PROVIDER_ENDPOINT is empty")
		}
		if operator.LPort <= 0 || operator.LPort > 65535 {
			return nil, fmt.Errorf("operator file has invalid lport %d", operator.LPort)
		}
		endpoint = "grpc+tls://" + net.JoinHostPort(host, strconv.Itoa(operator.LPort))
	}
	credential, err := json.Marshal(db.C2Credential{Cert: cert, Key: key, CA: ca, Token: token})
	if err != nil {
		return nil, err
	}
	return &defaultC2ProviderSeed{Endpoint: endpoint, Credential: credential}, nil
}

func resolveDefaultC2CompanyID(ctx context.Context, store *db.DB, configuredID int64) (int64, error) {
	if store == nil {
		return 0, errors.New("database unavailable")
	}
	if configuredID > 0 {
		var id int64
		err := store.QueryRowContext(ctx, `SELECT id FROM companies WHERE id=$1`, configuredID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return id, err
	}
	var id int64
	err := store.QueryRowContext(ctx, `SELECT id FROM companies ORDER BY id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func findC2ProviderByName(ctx context.Context, store *db.DB, companyID int64, name string) (*db.C2Provider, error) {
	providers, err := store.ListC2Providers(ctx, db.C2ProviderFilter{
		CompanyID: companyID,
		Query:     name,
	})
	if err != nil {
		return nil, err
	}
	for _, provider := range providers {
		if provider != nil && strings.EqualFold(provider.Name, name) {
			return provider, nil
		}
	}
	return nil, nil
}

// ensureDefaultC2Provider registers the local Sliver server once a company and
// the operator bundle both exist. It never updates or re-enables an existing
// provider: provider edits and disables remain under operator control.
func (s *Server) ensureDefaultC2Provider(ctx context.Context, cfg defaultC2ProviderConfig) (bool, error) {
	if cfg.FilePath == "" {
		return true, nil
	}
	seed, err := loadDefaultC2ProviderSeed(cfg.FilePath, cfg.Endpoint)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	store := s.accessDB()
	if store == nil {
		return false, errors.New("database unavailable")
	}
	companyID, err := resolveDefaultC2CompanyID(ctx, store, cfg.CompanyID)
	if err != nil || companyID <= 0 {
		return false, err
	}
	existing, err := findC2ProviderByName(ctx, store, companyID, cfg.Name)
	if err != nil {
		return false, err
	}
	if existing != nil {
		return true, nil
	}
	item, err := store.CreateC2Provider(ctx, db.C2ProviderInput{
		Name:       cfg.Name,
		CompanyID:  companyID,
		Endpoint:   seed.Endpoint,
		TLSMode:    "verify",
		Credential: seed.Credential,
	}, defaultC2ProviderActor)
	if err != nil {
		if errors.Is(err, db.ErrC2ProviderInvalid) && strings.Contains(err.Error(), "already exists") {
			return true, nil
		}
		return false, err
	}
	auditCompanyID := item.CompanyID
	if err := store.RecordAccessAudit(ctx, db.AccessAuditEvent{
		ActorType: "system",
		ActorID:   defaultC2ProviderActor,
		CompanyID: &auditCompanyID,
		Action:    "c2.provider.created",
		Target:    item.Name,
		After:     c2ProviderAuditView(item),
	}); err != nil {
		log.Printf("[c2] default provider audit failed: %v", err)
	}
	log.Printf("[c2] registered default C2 provider id=%d name=%q company=%d endpoint=%s",
		item.ID, item.Name, item.CompanyID, item.Endpoint)
	return true, nil
}

// bootstrapDefaultC2Provider performs one idempotent registration attempt. It
// reports done=false while the seed file or company is not available yet.
func (s *Server) bootstrapDefaultC2Provider(ctx context.Context) (bool, error) {
	cfg, err := defaultC2ProviderConfigFromEnv()
	if err != nil {
		return true, err
	}
	if cfg.FilePath == "" {
		return true, nil
	}
	return s.ensureDefaultC2Provider(ctx, cfg)
}

func (s *Server) runDefaultC2ProviderBootstrap(ctx context.Context) {
	cfg, err := defaultC2ProviderConfigFromEnv()
	if err != nil {
		log.Printf("[c2] default provider bootstrap disabled: %v", err)
		return
	}
	if cfg.FilePath == "" {
		return
	}
	ticker := time.NewTicker(defaultC2ProviderPollInterval)
	defer ticker.Stop()
	lastErr := ""
	waitingForCompany := false
	for {
		done, err := s.ensureDefaultC2Provider(ctx, cfg)
		if done {
			return
		}
		if err != nil {
			if msg := err.Error(); msg != lastErr {
				log.Printf("[c2] default provider bootstrap: %v", err)
				lastErr = msg
			}
		} else if !waitingForCompany {
			log.Printf("[c2] waiting for a company before registering the default C2 provider")
			waitingForCompany = true
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
