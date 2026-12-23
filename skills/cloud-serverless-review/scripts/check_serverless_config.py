#!/usr/bin/env python3
"""Offline static checks for serverless / FaaS templates.

Reads CloudFormation / SAM templates and Serverless Framework configuration from local files and
reports heuristic candidates for human review. It never calls a cloud API, never executes template
code and never expands CloudFormation intrinsics: values wrapped in CloudFormation tags such as
``!Ref`` / ``!Sub`` are kept as mapping markers and are not treated as literal strings.

Supported inputs:

* CloudFormation / SAM YAML or JSON (top-level ``Resources`` mapping);
* Serverless Framework YAML (top-level ``service`` / ``provider`` / ``functions``).

Usage:
    python check_serverless_config.py --template path/to/template.yaml
    python check_serverless_config.py --template ./infra
    python check_serverless_config.py --template template.yaml --json --fail-on high
    python check_serverless_config.py --list-rules

Exit codes: 0 = ran and nothing reached ``--fail-on``; 1 = findings reached ``--fail-on``;
2 = usage error, parse error, or a file that is not a recognised template shape.

Findings are candidates, not conclusions. Confirm each one against the deployed configuration and
``references/serverless-review-checklist.md`` before writing a report.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import asdict, dataclass, field
from pathlib import Path

SEVERITY_RANK = {"high": 0, "medium": 1, "low": 2, "info": 3}
SEVERITIES = ("high", "medium", "low", "info")
FAIL_THRESHOLDS = {"none": None, "info": 3, "low": 2, "medium": 1, "high": 0}
RULES = {
    "SLS-IAM-ADMIN": ("high", "Allow statement grants Action=* on Resource=* (full administrative access)"),
    "SLS-IAM-ACTION-WILDCARD": ("medium", "Allow statement uses wildcard actions without full admin"),
    "SLS-IAM-RESOURCE-WILDCARD": ("low", "Allow statement uses Resource=* with specific actions"),
    "SLS-IAM-MANAGED-ADMIN": ("high", "managed policy grants full administrative access"),
    "SLS-IAM-MANAGED-POWERUSER": ("medium", "managed policy grants broad power-user access"),
    "SLS-ENV-SECRET-LITERAL": ("medium", "secret-like environment variable holds a literal value"),
    "SLS-RUNTIME-REVIEW": ("info", "runtime is on the legacy review list; confirm vendor support"),
    "SLS-LAYER-UNPINNED": ("low", "Lambda layer ARN has no pinned version"),
    "SLS-PUBLIC-PERMISSION": ("high", "Lambda permission allows Principal * without source constraints"),
    "SLS-FUNCTION-URL-NONE": ("high", "Lambda Function URL declares AuthType NONE"),
    "SLS-ROUTE-NOAUTH": (
        "medium",
        "API Gateway route/method declares AuthorizationType NONE (REST method without ApiKeyRequired is low)",
    ),
    "SLS-LOG-RETENTION": ("info", "log group has no RetentionInDays"),
    "SLS-HTTP-NOAUTH": ("low", "Serverless Framework http event declares no authorizer"),
    "SLS-FUNCTION-URL": ("info", "Serverless Framework function declares a Function URL; confirm AuthType"),
}

SECRET_NAME_RE = re.compile(
    r"(?i)(secret|token|passw(?:or)?d|passwd|pwd|api[_-]?key|access[_-]?key"
    r"|private[_-]?key|credential|client[_-]?secret|auth[_-]?key)"
)
DYNAMIC_VALUE_PREFIXES = ("{{", "${", "${{")
PLACEHOLDER_VALUES = {
    "",
    "changeme",
    "change-me",
    "change_me",
    "todo",
    "example",
    "placeholder",
    "none",
    "null",
    "your-value-here",
}

# Deliberately conservative: these runtimes are old enough that a support-window check is worth a
# reminder. The script does not embed vendor end-of-life dates, so the finding is info-level only.
LEGACY_RUNTIMES = {
    "python2.7",
    "python3.6",
    "python3.7",
    "python3.8",
    "nodejs",
    "nodejs4.3",
    "nodejs6.10",
    "nodejs8.10",
    "nodejs10.x",
    "nodejs12.x",
    "nodejs14.x",
    "nodejs16.x",
    "dotnetcore1.0",
    "dotnetcore2.0",
    "dotnetcore2.1",
    "dotnetcore3.1",
    "dotnet6",
    "go1.x",
    "java8",
    "ruby2.5",
}
ADMIN_MANAGED_POLICIES = {"administratoraccess"}
POWERUSER_MANAGED_POLICIES = {"poweruseraccess"}
LAYER_ARN_PINNED_RE = re.compile(r":layer:[^:]+:\d+$")
TEMPLATE_NAME_RE = re.compile(
    r"^(?:serverless\.ya?ml|template\.ya?ml|template\.json|.+\.template\.ya?ml|.+\.template\.json)$",
    re.IGNORECASE,
)


@dataclass(frozen=True)
class Finding:
    rule: str
    severity: str
    source: str
    target: str
    message: str


@dataclass
class Analysis:
    findings: list[Finding] = field(default_factory=list)
    functions: int = 0
    iam_statements: int = 0


@dataclass
class ScanResult:
    files: list[str] = field(default_factory=list)
    findings: list[Finding] = field(default_factory=list)
    errors: list[str] = field(default_factory=list)
    functions: int = 0
    iam_statements: int = 0


def _as_list(value: object) -> list[object]:
    if isinstance(value, list):
        return value
    if value is None:
        return []
    return [value]


def _string_list(value: object) -> list[str]:
    if isinstance(value, str):
        return [value]
    if isinstance(value, list):
        return [item for item in value if isinstance(item, str)]
    return []


def _check_statement(statement: object, source: str, target: str, out: Analysis) -> None:
    if not isinstance(statement, dict):
        return
    out.iam_statements += 1
    if str(statement.get("Effect", "")).strip().lower() != "allow":
        return
    actions = _string_list(statement.get("Action"))
    resources = _string_list(statement.get("Resource"))
    admin_action = any(action.strip() == "*" for action in actions)
    wildcard_action = any("*" in action for action in actions)
    wildcard_resource = any(resource.strip() == "*" for resource in resources)
    if admin_action and wildcard_resource:
        out.findings.append(
            Finding(
                "SLS-IAM-ADMIN",
                "high",
                source,
                target,
                "Allow statement grants Action=* on Resource=* (full administrative access).",
            )
        )
    elif wildcard_action:
        wildcards = ", ".join(action for action in actions if "*" in action)
        out.findings.append(
            Finding(
                "SLS-IAM-ACTION-WILDCARD",
                "medium",
                source,
                target,
                f"Allow statement uses wildcard actions ({wildcards}); scope it to the actions the function calls.",
            )
        )
    elif wildcard_resource:
        out.findings.append(
            Finding(
                "SLS-IAM-RESOURCE-WILDCARD",
                "low",
                source,
                target,
                "Allow statement uses Resource=* with specific actions; confirm the function cannot reach resources outside its purpose.",
            )
        )


def _check_managed_policy_arns(arns: object, source: str, target: str, out: Analysis) -> None:
    for arn in _string_list(arns):
        name = arn.rstrip("/").rsplit("/", 1)[-1].strip().lower()
        if name in ADMIN_MANAGED_POLICIES:
            out.findings.append(
                Finding(
                    "SLS-IAM-MANAGED-ADMIN",
                    "high",
                    source,
                    target,
                    f"Managed policy {arn} grants full administrative access.",
                )
            )
        elif name in POWERUSER_MANAGED_POLICIES:
            out.findings.append(
                Finding(
                    "SLS-IAM-MANAGED-POWERUSER",
                    "medium",
                    source,
                    target,
                    f"Managed policy {arn} grants broad access; confirm the function needs it.",
                )
            )


def _check_policy_document(document: object, source: str, target: str, out: Analysis) -> None:
    if not isinstance(document, dict):
        return
    for index, statement in enumerate(_as_list(document.get("Statement"))):
        _check_statement(statement, source, f"{target}.Statement[{index}]", out)


def _check_sam_policies(policies: object, source: str, target: str, out: Analysis) -> None:
    for index, item in enumerate(_as_list(policies)):
        item_target = f"{target}[{index}]"
        if isinstance(item, str):
            _check_managed_policy_arns([item], source, item_target, out)
        elif isinstance(item, dict):
            if "Statement" in item:
                _check_policy_document(item, source, item_target, out)
            elif "PolicyDocument" in item:
                _check_policy_document(item.get("PolicyDocument"), source, f"{item_target}.PolicyDocument", out)


def _check_environment(environment: object, source: str, target: str, out: Analysis) -> None:
    if not isinstance(environment, dict):
        return
    for name, value in environment.items():
        if not isinstance(name, str) or not isinstance(value, str):
            continue
        if not SECRET_NAME_RE.search(name):
            continue
        stripped = value.strip()
        if not stripped:
            continue
        if stripped.lower() in PLACEHOLDER_VALUES:
            continue
        if stripped.startswith(DYNAMIC_VALUE_PREFIXES) or stripped.startswith("<"):
            continue
        out.findings.append(
            Finding(
                "SLS-ENV-SECRET-LITERAL",
                "medium",
                source,
                f"{target}.{name}",
                f"Environment variable {name} looks like a secret and is a literal in the template; "
                "confirm it is not a real credential and use a secret manager / dynamic reference.",
            )
        )


def _check_runtime(runtime: object, source: str, target: str, out: Analysis) -> None:
    if isinstance(runtime, str) and runtime.strip().lower() in LEGACY_RUNTIMES:
        out.findings.append(
            Finding(
                "SLS-RUNTIME-REVIEW",
                "info",
                source,
                target,
                f"Runtime {runtime} is on the legacy list; check the provider's current runtime support policy.",
            )
        )


def _check_layers(layers: object, source: str, target: str, out: Analysis) -> None:
    for layer in _string_list(layers):
        if ":layer:" in layer and not LAYER_ARN_PINNED_RE.search(layer):
            out.findings.append(
                Finding(
                    "SLS-LAYER-UNPINNED",
                    "low",
                    source,
                    target,
                    f"Layer ARN {layer} has no version suffix; pin :<version> so a new layer publish cannot change the function.",
                )
            )


def _check_lambda_permission(props: dict, source: str, target: str, out: Analysis) -> None:
    principal = props.get("Principal")
    if not isinstance(principal, str) or principal.strip() != "*":
        return
    if props.get("SourceArn") or props.get("SourceAccount"):
        return
    function_url_auth = props.get("FunctionUrlAuthType")
    if isinstance(function_url_auth, str) and function_url_auth.strip().upper() == "AWS_IAM":
        return
    out.findings.append(
        Finding(
            "SLS-PUBLIC-PERMISSION",
            "high",
            source,
            target,
            "Lambda permission allows Principal * without SourceArn / SourceAccount / AWS_IAM Function URL conditions.",
        )
    )


def analyze_cloudformation(resources: dict, source: str) -> Analysis:
    out = Analysis()
    for logical_id, resource in resources.items():
        if not isinstance(resource, dict):
            continue
        resource_type = resource.get("Type")
        raw_props = resource.get("Properties")
        props = raw_props if isinstance(raw_props, dict) else {}
        target = f"Resources.{logical_id}"

        if resource_type in ("AWS::Serverless::Function", "AWS::Lambda::Function"):
            out.functions += 1
            environment = props.get("Environment")
            variables = environment.get("Variables") if isinstance(environment, dict) else None
            _check_environment(variables, source, f"{target}.Environment.Variables", out)
            _check_runtime(props.get("Runtime"), source, f"{target}.Runtime", out)
            _check_layers(props.get("Layers"), source, f"{target}.Layers", out)
            _check_sam_policies(props.get("Policies"), source, f"{target}.Policies", out)
        elif resource_type == "AWS::IAM::Role":
            for index, policy in enumerate(_as_list(props.get("Policies"))):
                if isinstance(policy, dict):
                    _check_policy_document(
                        policy.get("PolicyDocument"), source, f"{target}.Policies[{index}]", out
                    )
            _check_managed_policy_arns(
                props.get("ManagedPolicyArns"), source, f"{target}.ManagedPolicyArns", out
            )
        elif resource_type == "AWS::IAM::Policy":
            _check_policy_document(props.get("PolicyDocument"), source, f"{target}.PolicyDocument", out)
        elif resource_type == "AWS::Lambda::Url":
            auth_type = props.get("AuthType")
            if isinstance(auth_type, str) and auth_type.strip().upper() == "NONE":
                out.findings.append(
                    Finding(
                        "SLS-FUNCTION-URL-NONE",
                        "high",
                        source,
                        target,
                        "Function URL declares AuthType NONE (anonymous invoke URL); confirm the handler authenticates callers or switch to AWS_IAM.",
                    )
                )
        elif resource_type == "AWS::Lambda::Permission":
            _check_lambda_permission(props, source, target, out)
        elif resource_type == "AWS::ApiGatewayV2::Route":
            auth_type = props.get("AuthorizationType")
            if isinstance(auth_type, str) and auth_type.strip().upper() == "NONE":
                out.findings.append(
                    Finding(
                        "SLS-ROUTE-NOAUTH",
                        "medium",
                        source,
                        target,
                        "HTTP API route declares AuthorizationType NONE; confirm the route is meant to be public.",
                    )
                )
        elif resource_type == "AWS::ApiGateway::Method":
            auth_type = props.get("AuthorizationType")
            if (
                isinstance(auth_type, str)
                and auth_type.strip().upper() == "NONE"
                and props.get("ApiKeyRequired") is not True
            ):
                out.findings.append(
                    Finding(
                        "SLS-ROUTE-NOAUTH",
                        "low",
                        source,
                        target,
                        "REST API method declares AuthorizationType NONE without ApiKeyRequired; confirm the method is meant to be public.",
                    )
                )
        elif resource_type == "AWS::Logs::LogGroup":
            if "RetentionInDays" not in props:
                out.findings.append(
                    Finding(
                        "SLS-LOG-RETENTION",
                        "info",
                        source,
                        target,
                        "Log group has no RetentionInDays; logs are retained indefinitely unless changed elsewhere.",
                    )
                )
    return out


def analyze_serverless_framework(document: dict, source: str) -> Analysis:
    out = Analysis()
    provider = document.get("provider")
    provider = provider if isinstance(provider, dict) else {}
    _check_environment(provider.get("environment"), source, "provider.environment", out)
    _check_runtime(provider.get("runtime"), source, "provider.runtime", out)
    for index, statement in enumerate(_as_list(provider.get("iamRoleStatements"))):
        _check_statement(statement, source, f"provider.iamRoleStatements[{index}]", out)

    functions = document.get("functions")
    if not isinstance(functions, dict):
        return out
    for name, function in functions.items():
        if not isinstance(function, dict):
            continue
        out.functions += 1
        target = f"functions.{name}"
        _check_environment(function.get("environment"), source, f"{target}.environment", out)
        _check_runtime(function.get("runtime"), source, f"{target}.runtime", out)
        _check_layers(function.get("layers"), source, f"{target}.layers", out)
        for index, statement in enumerate(_as_list(function.get("iamRoleStatements"))):
            _check_statement(statement, source, f"{target}.iamRoleStatements[{index}]", out)
        for index, event in enumerate(_as_list(function.get("events"))):
            if not isinstance(event, dict):
                continue
            for kind in ("http", "httpApi"):
                config = event.get(kind)
                if isinstance(config, dict) and "authorizer" not in config:
                    out.findings.append(
                        Finding(
                            "SLS-HTTP-NOAUTH",
                            "low",
                            source,
                            f"{target}.events[{index}].{kind}",
                            "http event declares no authorizer; confirm authentication happens in the handler, a gateway authorizer or a resource policy.",
                        )
                    )
        if function.get("url"):
            out.findings.append(
                Finding(
                    "SLS-FUNCTION-URL",
                    "info",
                    source,
                    f"{target}.url",
                    "Function URL is declared; confirm its AuthType / authorizer (AWS_IAM vs NONE).",
                )
            )
    return out


def analyze_document(document: object, source: str) -> Analysis | None:
    if not isinstance(document, dict):
        return None
    resources = document.get("Resources")
    if isinstance(resources, dict):
        return analyze_cloudformation(resources, source)
    if "functions" in document or "provider" in document:
        return analyze_serverless_framework(document, source)
    return None


def _load_yaml(text: str) -> object:
    try:
        import yaml
    except ImportError as exc:  # pragma: no cover - exercised only without PyYAML
        raise RuntimeError("PyYAML is required for YAML input: python -m pip install pyyaml") from exc

    class CfnLoader(yaml.SafeLoader):
        pass

    def _intrinsic(loader: yaml.Loader, tag_suffix: str, node: yaml.Node) -> dict:
        if isinstance(node, yaml.ScalarNode):
            value: object = loader.construct_scalar(node)
        elif isinstance(node, yaml.SequenceNode):
            value = loader.construct_sequence(node, deep=True)
        else:
            value = loader.construct_mapping(node, deep=True)
        return {f"Fn::{tag_suffix.lstrip('!')}": value}

    CfnLoader.add_multi_constructor("!", _intrinsic)
    return yaml.load(text, Loader=CfnLoader)  # noqa: S506 - SafeLoader subclass


def load_document(path: Path) -> object:
    text = path.read_text(encoding="utf-8")
    if path.suffix.lower() == ".json":
        return json.loads(text)
    return _load_yaml(text)


def collect_files(paths: list[str]) -> tuple[list[Path], list[str]]:
    files: list[Path] = []
    errors: list[str] = []
    for raw in paths:
        candidate = Path(raw)
        if candidate.is_dir():
            matched = sorted(
                path
                for path in candidate.rglob("*")
                if path.is_file()
                and TEMPLATE_NAME_RE.match(path.name)
                and "node_modules" not in path.parts
                and ".git" not in path.parts
            )
            if not matched:
                errors.append(f"{candidate}: no serverless / CloudFormation template file found")
            files.extend(matched)
        elif candidate.is_file():
            files.append(candidate)
        else:
            errors.append(f"{candidate}: path not found")

    seen: set[Path] = set()
    unique: list[Path] = []
    for path in files:
        resolved = path.resolve()
        if resolved not in seen:
            seen.add(resolved)
            unique.append(path)
    return unique, errors


def scan_paths(paths: list[str]) -> ScanResult:
    result = ScanResult()
    files, errors = collect_files(paths)
    result.errors.extend(errors)
    for path in files:
        result.files.append(str(path))
        try:
            document = load_document(path)
        except Exception as exc:  # noqa: BLE001 - any parse failure is reported as a scan error
            result.errors.append(f"{path}: cannot parse as JSON/YAML: {exc}")
            continue
        analysis = analyze_document(document, str(path))
        if analysis is None:
            result.errors.append(
                f"{path}: unrecognised template (expected CloudFormation/SAM Resources or Serverless Framework provider/functions)"
            )
            continue
        result.findings.extend(analysis.findings)
        result.functions += analysis.functions
        result.iam_statements += analysis.iam_statements
    result.findings.sort(
        key=lambda finding: (
            SEVERITY_RANK.get(finding.severity, 9),
            finding.source,
            finding.target,
            finding.rule,
        )
    )
    return result


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Offline heuristic checks for CloudFormation / SAM / Serverless Framework templates."
    )
    parser.add_argument(
        "--template",
        "-t",
        action="append",
        dest="templates",
        default=[],
        help="template file or directory to scan; repeatable",
    )
    parser.add_argument("--json", action="store_true", help="print machine-readable JSON")
    parser.add_argument(
        "--fail-on",
        choices=["none", "info", "low", "medium", "high"],
        default="none",
        help="exit 1 when at least one finding reaches this severity (default: none)",
    )
    parser.add_argument("--list-rules", action="store_true", help="print rule ids, default severities and descriptions")
    args = parser.parse_args(argv)
    if args.list_rules:
        for rule, (severity, description) in RULES.items():
            print(f"{rule:26} {severity:6} {description}")
        return 0
    if not args.templates:
        parser.error("at least one --template is required")

    result = scan_paths(args.templates)
    counts = {severity: sum(1 for finding in result.findings if finding.severity == severity) for severity in SEVERITIES}

    if args.json:
        print(
            json.dumps(
                {
                    "files": result.files,
                    "summary": {
                        "files": len(result.files),
                        "functions": result.functions,
                        "iam_statements": result.iam_statements,
                        "findings": len(result.findings),
                        "by_severity": counts,
                    },
                    "findings": [asdict(finding) for finding in result.findings],
                    "errors": result.errors,
                },
                ensure_ascii=True,
                indent=2,
            )
        )
    else:
        print(
            f"check_serverless_config: {len(result.files)} file(s), "
            f"{result.functions} function(s), {result.iam_statements} IAM statement(s)"
        )
        for error in result.errors:
            print(f"ERROR {error}")
        for finding in result.findings:
            print(f"{finding.severity.upper():6} {finding.rule}  {finding.source} :: {finding.target}")
            print(f"       {finding.message}")
        summary = ", ".join(f"{counts[severity]} {severity}" for severity in SEVERITIES)
        print(f"{len(result.findings)} finding(s): {summary}")

    if result.errors:
        return 2
    threshold = FAIL_THRESHOLDS[args.fail_on]
    if threshold is not None and any(
        SEVERITY_RANK.get(finding.severity, 9) <= threshold for finding in result.findings
    ):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
