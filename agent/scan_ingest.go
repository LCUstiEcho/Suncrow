package agent

import (
	"bufio"
	"bytes"
	"errors"
	"io"

	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
)

const (
	scanNotableMax = ingest.NotableMax
	scanMaxItems   = ingest.MaxItems
)

var (
	scanURL       = ingest.URL
	stripUserinfo = ingest.StripUserinfo
)

// scanIngest adapts the shared scan/ingest result to the agent's insert_assets
// and record_fact input types. The pure parser lives in scan/ingest so the
// native scan node can reuse it without importing the agent package.
type scanIngest struct {
	Events, Ports, Skipped, Oversized, OverCap int
	Truncated                                  bool
	hosts, urls                                map[string]bool
	Assets                                     []assetInputItem
	IngestAssets                               []ingest.Asset
	Facts                                      []factItem
	Notable                                    map[string][]string
}

func newScanIngest() *scanIngest {
	return &scanIngest{hosts: map[string]bool{}, urls: map[string]bool{}, Notable: map[string][]string{}}
}

func (s *scanIngest) merge(res *ingest.Result) {
	if res == nil {
		return
	}
	s.Events += res.Events
	s.Ports += res.Ports
	s.Skipped += res.Skipped
	s.Oversized += res.Oversized
	s.OverCap += res.OverCap
	s.Truncated = s.Truncated || res.Truncated
	for kind, items := range res.Notable {
		s.Notable[kind] = append(s.Notable[kind], items...)
	}
	for h := range res.Hosts() {
		s.hosts[h] = true
	}
	for u := range res.URLs() {
		s.urls[u] = true
	}
	for _, a := range res.Assets {
		s.IngestAssets = append(s.IngestAssets, a)
		item := assetInputItem{
			Type:          a.Type,
			Domain:        a.Domain,
			ICP:           a.ICP,
			RecordType:    a.RecordType,
			RecordValue:   a.RecordValue,
			IP:            a.IP,
			BoundDomains:  a.BoundDomains,
			AppName:       a.AppName,
			BundleID:      a.BundleID,
			Category:      a.Category,
			Description:   a.Description,
			AppICP:        a.AppICP,
			URL:           a.URL,
			Technologies:  a.Technologies,
			StatusCode:    a.StatusCode,
			ContentLength: a.ContentLength,
			PageTitle:     a.PageTitle,
			FaviconMMH3:   a.FaviconMMH3,
			FaviconURL:    a.FaviconURL,
			Auth:          a.Auth,
			ServiceName:   a.ServiceName,
			ServiceIP:     a.ServiceIP,
			Port:          a.Port,
			Proto:         a.Proto,
			Method:        a.Method,
			Params:        a.Params,
		}
		for _, p := range a.OpenPorts {
			item.OpenPorts = append(item.OpenPorts, db.PortService{Port: p.Port, Protocol: p.Protocol, Service: p.Service})
		}
		s.Assets = append(s.Assets, item)
	}
	for _, f := range res.Facts {
		s.Facts = append(s.Facts, factItem{Summary: f.Summary, Detail: f.Detail, Source: f.Source})
	}
}

func readScanFormat(format string, r io.Reader, s *scanIngest) error {
	res := ingest.NewResult()
	err := ingest.Read(format, r, res)
	s.merge(res)
	return err
}

func readNmapXML(r io.Reader, s *scanIngest) error {
	return readScanFormat("nmap-xml", r, s)
}

func readFfufJSON(r io.Reader, s *scanIngest) error {
	return readScanFormat("ffuf-json", r, s)
}

// readJSONLines is retained for the bbot importer, which deliberately does not
// use the scan parser.
func readJSONLines(r io.Reader, fn func(line []byte)) (int, error) {
	oversized := 0
	br := bufio.NewReaderSize(r, bbotMaxLineBytes)
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			oversized++
			line = nil
		}
		if len(bytes.TrimSpace(line)) > 0 {
			fn(line)
		}
		if errors.Is(err, io.EOF) {
			return oversized, nil
		}
		if err != nil {
			return oversized, err
		}
	}
}
