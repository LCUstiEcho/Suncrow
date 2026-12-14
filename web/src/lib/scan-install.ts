export type ScanInstallOptions = {
  autoInstall: boolean;
  // Path to a PEM bundle on the target host. Used both to download the
  // installer and to let the installer verify the control plane and registry.
  caFile?: string;
  // Experimental escape hatch for self-signed endpoints while a CA is being
  // rolled out. Never used for the enrollment request itself.
  insecureTLS?: boolean;
  // Run the environment checks only; do not install Docker or start a node.
  checkOnly?: boolean;
};

function shQuote(value: string): string {
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

export function buildInstallCommand(
  baseURL: string,
  token: string,
  engineImage: string,
  engineDigest: string,
  options: boolean | ScanInstallOptions,
) {
  const opts: ScanInstallOptions = typeof options === "boolean" ? { autoInstall: options } : options;
  const base = baseURL.replace(/\/+$/, "");
  const caFile = opts.caFile?.trim() ?? "";
  let curlTLS = "";
  let wgetTLS = "";
  if (caFile) {
    curlTLS = `--cacert ${shQuote(caFile)}`;
    wgetTLS = `--ca-certificate=${shQuote(caFile)}`;
  } else if (opts.insecureTLS) {
    curlTLS = "-k";
    wgetTLS = "--no-check-certificate";
  }
  return [
    `(`,
    `set -e`,
    ``,
    `if [ "$(id -u)" -eq 0 ]; then`,
    `  SUDO=""`,
    `elif command -v sudo >/dev/null 2>&1; then`,
    `  SUDO="sudo"`,
    `else`,
    `  echo 'root privileges or sudo are required' >&2`,
    `  exit 1`,
    `fi`,
    ``,
    `if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1 && ! command -v busybox >/dev/null 2>&1; then`,
    `  if command -v apt-get >/dev/null 2>&1; then`,
    `    $SUDO apt-get update && $SUDO DEBIAN_FRONTEND=noninteractive apt-get install -y curl`,
    `  elif command -v dnf >/dev/null 2>&1; then`,
    `    $SUDO dnf install -y curl`,
    `  elif command -v yum >/dev/null 2>&1; then`,
    `    $SUDO yum install -y curl`,
    `  elif command -v apk >/dev/null 2>&1; then`,
    `    $SUDO apk add --no-cache curl`,
    `  else`,
    `    echo 'install curl, wget or busybox wget first' >&2`,
    `    exit 1`,
    `  fi`,
    `fi`,
    ``,
    `if command -v curl >/dev/null 2>&1; then`,
    `  curl -fsSL \\`,
    `    -H 'X-Scan-Registration-Token: ${token}' \\`,
    ...(curlTLS ? [`    ${curlTLS} \\`] : []),
    `    ${base}/api/scan-node/v1/install.sh \\`,
    `    -o /tmp/suncrow-scan-node-install.sh`,
    `elif command -v wget >/dev/null 2>&1; then`,
    `  wget -qO /tmp/suncrow-scan-node-install.sh \\`,
    ...(wgetTLS ? [`    ${wgetTLS} \\`] : []),
    `    --header='X-Scan-Registration-Token: ${token}' \\`,
    `    ${base}/api/scan-node/v1/install.sh`,
    `elif command -v busybox >/dev/null 2>&1; then`,
    `  busybox wget -qO /tmp/suncrow-scan-node-install.sh \\`,
    `    --header='X-Scan-Registration-Token: ${token}' \\`,
    `    ${base}/api/scan-node/v1/install.sh`,
    `else`,
    `  echo 'curl, wget or busybox wget is required to download the installer' >&2`,
    `  exit 1`,
    `fi`,
    ``,
    `$SUDO SUNCROW_SCAN_CONTROL_PLANE='${base}' \\`,
    `  SUNCROW_SCAN_REGISTRATION_TOKEN='${token}' \\`,
    `  SUNCROW_SCAN_ENGINE_IMAGE='${engineImage}' \\`,
    `  SUNCROW_SCAN_ENGINE_DIGEST='${engineDigest}' \\`,
    `  SUNCROW_SCAN_AUTO_INSTALL='${opts.autoInstall ? "1" : "0"}' \\`,
    ...(caFile ? [`  SUNCROW_SCAN_CA_FILE=${shQuote(caFile)} \\`] : []),
    ...(opts.checkOnly ? [`  SUNCROW_SCAN_CHECK_ONLY='1' \\`] : []),
    `  sh /tmp/suncrow-scan-node-install.sh`,
    `)`,
  ].join("\n");
}
