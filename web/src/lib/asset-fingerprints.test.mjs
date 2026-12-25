import { serviceFingerprintItems } from "./asset-fingerprints.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("serviceFingerprintItems shows Cloudflare once as a CDN", () => {
  assert.deepEqual(
    serviceFingerprintItems({
      cdn_name: "Cloudflare",
      web_server: "cloudflare",
      technologies: ["Cloudflare", "Google Cloud Trace", "HSTS"],
    }),
    ["CDN · Cloudflare", "Google Cloud Trace", "HSTS"],
  );
});

test("serviceFingerprintItems keeps distinct products from the same vendor", () => {
  assert.deepEqual(
    serviceFingerprintItems({
      cdn_name: "Cloudflare",
      technologies: ["Cloudflare-product"],
    }),
    ["CDN · Cloudflare", "Cloudflare-product"],
  );
});

test("serviceFingerprintItems dedupes case and whitespace while preserving order", () => {
  assert.deepEqual(
    serviceFingerprintItems({
      web_server: "  nginx/1.24  ",
      technologies: ["NGINX/1.24", "React", "react"],
    }),
    ["nginx/1.24", "React"],
  );
});

test("serviceFingerprintItems ignores empty values", () => {
  assert.deepEqual(serviceFingerprintItems({ web_server: " ", technologies: ["", "HSTS"] }), ["HSTS"]);
});
