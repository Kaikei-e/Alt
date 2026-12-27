#!/usr/bin/env python3
"""Production compose upstream wiring and env-template drift.

Static checks only (PyYAML, no docker): the URLs that production compose
hands to a client must reach a listener that serves the call, over mTLS
where the client refuses anything else, and the operator env templates must
not override a compose default with a value that no longer works.

Run:
    python3 scripts/tests/test-compose-prod-env-wiring.py
"""

from __future__ import annotations

import importlib.util
import pathlib
import re
import shlex
import subprocess
import sys
import tempfile
from collections.abc import Callable

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))

from compose_include import (  # noqa: E402 - needs the sys.path entry added above
    load_yaml,
    production_compose_files,
    production_services,
)

MANIFEST = ROOT / "deploy" / "host-prereqs.yaml"

# The host .env checker owns the dead-value rules; the templates must pass the
# same rules the alt-deploy host preflight applies to a production .env.
_spec = importlib.util.spec_from_file_location(
    "check_env_overrides", ROOT / "scripts" / "check-env-overrides.py"
)
assert _spec is not None
assert _spec.loader is not None
overrides = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(overrides)


class _Results:
    def __init__(self) -> None:
        self.passed = 0
        self.failed = 0


RESULTS = _Results()

INTERP_DEFAULT = re.compile(r"^\$\{(?P<var>[A-Za-z_][A-Za-z0-9_]*):?-(?P<default>[^}]*)\}$")


def check(name: str, condition: Callable[[], bool]) -> None:
    try:
        ok = bool(condition())
    except Exception as exc:  # noqa: BLE001 - test check wrapper converts unexpected errors into FAIL
        sys.stdout.write(f"  FAIL  {name} ({type(exc).__name__}: {exc})\n")
        RESULTS.failed += 1
        return
    if ok:
        sys.stdout.write(f"  PASS  {name}\n")
        RESULTS.passed += 1
    else:
        sys.stdout.write(f"  FAIL  {name}\n")
        RESULTS.failed += 1


def env_map(svc: dict) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, dict):
        return {str(k): "" if v is None else str(v) for k, v in env.items()}
    out: dict[str, str] = {}
    for item in env:
        key, _, value = str(item).partition("=")
        out[key] = value
    return out


def effective(value: str) -> str:
    """What the container sees when the operator leaves the variable unset."""
    m = INTERP_DEFAULT.match(value)
    return m.group("default") if m else value


def peers(svc: dict) -> set[str]:
    raw = effective(env_map(svc).get("MTLS_ALLOWED_PEERS", ""))
    return {p.strip() for p in raw.split(",") if p.strip() and p.strip() != "disabled"}


def compose_defaults() -> dict[str, set[str]]:
    """{VAR: {default, ...}} for every `${VAR:-default}` env entry in production."""
    found: dict[str, set[str]] = {}
    for path in production_compose_files():
        for svc in (load_yaml(path).get("services") or {}).values():
            if not isinstance(svc, dict):
                continue
            for value in env_map(svc).values():
                m = INTERP_DEFAULT.match(value)
                if m:
                    found.setdefault(m.group("var"), set()).add(m.group("default"))
    return found


services = production_services()
backend = env_map(services["alt-backend"])
acolyte = env_map(services["acolyte-orchestrator"])
search_indexer = services["search-indexer"]
pre_processor = services["pre-processor"]

sys.stdout.write("alt-backend upstreams (the clients refuse non-https and exit the process)\n")
for var, want in (
    ("SEARCH_INDEXER_CONNECT_URL", "https://search-indexer:9443"),
    ("PRE_PROCESSOR_URL", "https://pre-processor:9443"),
    ("PRE_PROCESSOR_CONNECT_URL", "https://pre-processor:9443"),
):
    check(
        f"alt-backend {var} is {want}",
        lambda var=var, want=want: effective(backend.get(var, "")) == want,
    )
for name, svc in (("search-indexer", search_indexer), ("pre-processor", pre_processor)):
    check(
        f"{name} serves mTLS on :9443",
        lambda svc=svc: (
            env_map(svc).get("MTLS_PORT") == "9443"
            and effective(env_map(svc).get("MTLS_LISTEN", "")) == "true"
        ),
    )
    check(f"{name} admits the alt-backend leaf", lambda svc=svc: "alt-backend" in peers(svc))
check(
    "alt-backend presents a client leaf",
    lambda: all(backend.get(k) for k in ("MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE")),
)

datahub = env_map(services["alt-data-hub"])
mq_hub = services["mq-hub"]

sys.stdout.write(
    "mq-hub callers (ADR-001090 Stage 3: mTLS only on :9443, shared Bearer token retired)\n"
)
for caller_name, caller_env in (("alt-backend", backend), ("alt-data-hub", datahub)):
    check(
        f"{caller_name} MQHUB_CONNECT_URL is interpolated with default https://mq-hub:9443",
        lambda caller_env=caller_env: (
            caller_env.get("MQHUB_CONNECT_URL") == "${MQHUB_CONNECT_URL:-https://mq-hub:9443}"
        ),
    )
check(
    "alt-harvester does not point MQHUB_CONNECT_URL at retired plaintext mq-hub:9500",
    lambda: "mq-hub:9500" not in env_map(services["alt-harvester"]).get("MQHUB_CONNECT_URL", ""),
)
check(
    "mq-hub serves mTLS on :9443",
    lambda: (
        env_map(mq_hub).get("MTLS_PORT") == "9443"
        and effective(env_map(mq_hub).get("MTLS_LISTEN", "")) == "true"
    ),
)
for peer in ("alt-backend", "alt-data-hub"):
    check(
        f"mq-hub admits the {peer} leaf",
        lambda peer=peer: peer in peers(mq_hub),
    )
check(
    "alt-data-hub presents a client leaf",
    lambda: all(
        datahub.get(k)
        for k in ("DATAHUB_TLS_CERT_FILE", "DATAHUB_TLS_KEY_FILE", "DATAHUB_TLS_CA_FILE")
    ),
)
check(
    "production compose retires mqhub_auth_token secret and MQHUB_AUTH_TOKEN* env vars",
    lambda: (
        "mqhub_auth_token" not in (load_yaml(ROOT / "compose" / "base.yaml").get("secrets") or {})
        and all(
            "mqhub_auth_token" not in (svc.get("secrets") or [])
            and "MQHUB_AUTH_TOKEN" not in env_map(svc)
            and "MQHUB_AUTH_TOKEN_FILE" not in env_map(svc)
            for svc in services.values()
        )
    ),
)

sys.stdout.write("acolyte-orchestrator search (search-indexer :9300 is health-only)\n")
check(
    "acolyte SEARCH_INDEXER_URL defaults to https://search-indexer:9443",
    lambda: effective(acolyte.get("SEARCH_INDEXER_URL", "")) == "https://search-indexer:9443",
)
check(
    "acolyte presents its leaf by default",
    lambda: effective(acolyte.get("MTLS_ENFORCE", "")) == "true",
)
check(
    "search-indexer admits the acolyte-orchestrator leaf",
    lambda: "acolyte-orchestrator" in peers(search_indexer),
)

sys.stdout.write("acolyte-orchestrator inbound mTLS (plaintext :8090 is health-only)\n")
check(
    "acolyte PEER_IDENTITY_STRICT defaults to true",
    lambda: (
        acolyte.get("PEER_IDENTITY_STRICT") == "${ACOLYTE_ORCHESTRATOR_PEER_IDENTITY_STRICT:-true}"
        and effective(acolyte.get("PEER_IDENTITY_STRICT", "")) == "true"
    ),
)
check(
    "acolyte PEER_IDENTITY_TRUSTED is off",
    lambda: effective(acolyte.get("PEER_IDENTITY_TRUSTED", "")) == "off",
)
check(
    "acolyte publishes no plaintext :8090 host port",
    lambda: not (services["acolyte-orchestrator"].get("ports") or []),
)

sys.stdout.write("knowledge-sovereign mTLS callers and Stage 3c retirement (ADR-001089)\n")
sovereign = services["knowledge-sovereign"]
check(
    "knowledge-sovereign serves mTLS on :9443",
    lambda: (
        env_map(sovereign).get("MTLS_PORT") == "9443"
        and effective(env_map(sovereign).get("MTLS_LISTEN", "true")) == "true"
    ),
)
for caller, url_var, cert_keys, retired_env_vars, retired_secrets in (
    (
        "alt-backend",
        "SOVEREIGN_URL",
        ("MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE"),
        ("SOVEREIGN_BACKEND_TOKEN_FILE", "SOVEREIGN_OPERATOR_TOKEN_FILE"),
        ("sovereign_backend_token", "sovereign_operator_token"),
    ),
    (
        "alt-data-hub",
        "SOVEREIGN_URL",
        ("DATAHUB_TLS_CERT_FILE", "DATAHUB_TLS_KEY_FILE", "DATAHUB_TLS_CA_FILE"),
        ("SOVEREIGN_DATAHUB_TOKEN_FILE",),
        ("sovereign_datahub_token",),
    ),
    (
        "alt-harvester",
        "SOVEREIGN_URL",
        ("MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE"),
        ("SOVEREIGN_HARVESTER_TOKEN_FILE",),
        ("sovereign_harvester_token",),
    ),
    (
        "rag-orchestrator",
        "RAG_ORCHESTRATOR_KNOWLEDGE_SOVEREIGN_URL",
        ("MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE"),
        ("SOVEREIGN_EVENT_TOKEN_FILE", "SOVEREIGN_EVENT_AUTH"),
        ("sovereign_rag_token",),
    ),
    (
        "recap-worker",
        "RECAP_KNOWLEDGE_SOVEREIGN_URL",
        ("MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE"),
        ("RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE", "RECAP_KNOWLEDGE_SOVEREIGN_AUTH"),
        ("sovereign_recap_token",),
    ),
):
    caller_env = env_map(services[caller])
    caller_secrets = {
        s if isinstance(s, str) else s.get("source")
        for s in (services[caller].get("secrets") or [])
    }
    check(
        f"{caller} {url_var} is https://knowledge-sovereign:9443",
        lambda caller_env=caller_env, url_var=url_var: (
            effective(caller_env.get(url_var, "")) == "https://knowledge-sovereign:9443"
        ),
    )
    check(
        f"knowledge-sovereign admits the {caller} leaf",
        lambda caller=caller: caller in peers(sovereign),
    )
    check(
        f"{caller} presents a client leaf for knowledge-sovereign",
        lambda caller_env=caller_env, cert_keys=cert_keys: all(
            caller_env.get(k) for k in cert_keys
        ),
    )
    check(
        f"{caller} has no sovereign Bearer token env vars",
        lambda caller_env=caller_env, retired_env_vars=retired_env_vars: (
            not any(k in caller_env for k in retired_env_vars)
        ),
    )
    check(
        f"{caller} mounts no sovereign Bearer token secret",
        lambda caller_secrets=caller_secrets, retired_secrets=retired_secrets: (
            not any(s in caller_secrets for s in retired_secrets)
        ),
    )
RETIRED_SOVEREIGN_TOKEN_SECRETS = {
    "sovereign_event_token",
    "sovereign_backend_token",
    "sovereign_operator_token",
    "sovereign_datahub_token",
    "sovereign_harvester_token",
    "sovereign_rag_token",
    "sovereign_recap_token",
}
sovereign_secrets = {
    s if isinstance(s, str) else s.get("source") for s in (sovereign.get("secrets") or [])
}
sovereign_env = env_map(sovereign)
compose_defined_secrets = {
    secret_name
    for path in production_compose_files()
    for secret_name in (load_yaml(path).get("secrets") or {})
}
sovereign_yaml_text = (ROOT / "compose" / "sovereign.yaml").read_text(encoding="utf-8")
check(
    "knowledge-sovereign mounts none of the 7 retired sovereign_*_token secrets",
    lambda: (
        not (RETIRED_SOVEREIGN_TOKEN_SECRETS & sovereign_secrets)
        and "sovereign_admin_token" in sovereign_secrets
    ),
)
check(
    "production compose defines none of the 7 retired sovereign_*_token secrets",
    lambda: (
        not (RETIRED_SOVEREIGN_TOKEN_SECRETS & compose_defined_secrets)
        and "sovereign_admin_token" in compose_defined_secrets
    ),
)
check(
    "knowledge-sovereign has no EVENT_TOKEN_FILE, EVENT_TOKEN, EVENT_AUTH, or non-admin *_TOKEN_FILE env",
    lambda: (
        not any(k in sovereign_env for k in ("EVENT_TOKEN_FILE", "EVENT_TOKEN", "EVENT_AUTH"))
        and not [k for k in sovereign_env if k.endswith("_TOKEN_FILE") and k != "ADMIN_TOKEN_FILE"]
        and sovereign_env.get("ADMIN_TOKEN_FILE") == "/run/secrets/sovereign_admin_token"
        and sovereign_env.get("USER_JWT_INTROSPECTION_URL")
        == "https://auth-hub:9443/internal/token/introspect"
    ),
)
check(
    "knowledge-sovereign keeps 127.0.0.1:9510:9500 only for health",
    lambda: (
        "127.0.0.1:9510:9500" in (sovereign.get("ports") or [])
        and "127.0.0.1:9511:9501" in (sovereign.get("ports") or [])
        and ":9500 serves the event-log RPC" not in sovereign_yaml_text
        and "EVENT_TOKEN_FILE" not in sovereign_yaml_text
    ),
)

sys.stdout.write("alt-butterfly-facade never calls auth-hub\n")
check(
    "alt-butterfly-facade carries no AUTH_HUB_INTERNAL_URL (the BFF has no auth-hub client)",
    lambda: "AUTH_HUB_INTERNAL_URL" not in env_map(services["alt-butterfly-facade"]),
)

sys.stdout.write("kratos cookie domain: empty is host-only, unset is a misconfiguration\n")
for name in ("kratos", "kratos-migrate"):
    check(
        f"{name} requires KRATOS_COOKIE_DOMAIN to be set (empty allowed)",
        lambda name=name: (
            re.fullmatch(
                r"\$\{KRATOS_COOKIE_DOMAIN\?[^}]+\}",
                env_map(services[name]).get("KRATOS_COOKIE_DOMAIN", ""),
            )
            is not None
        ),
    )

defaults = compose_defaults()
manifest = load_yaml(MANIFEST)
required_env = manifest.get("required_env") or []
rules = overrides.load_rules(MANIFEST)
compose_text = "\n".join(path.read_text(encoding="utf-8") for path in production_compose_files())

sys.stdout.write("deploy/host-prereqs.yaml env rules stay in lockstep with compose\n")
check(
    "https-only-upstream covers exactly the keys compose defaults to an https URL",
    lambda: (
        set(rules.keys_for("https-only-upstream"))
        == {k for k, ds in defaults.items() if any(d.startswith("https://") for d in ds)}
    ),
)
check(
    "every production service that sets MTLS_ALLOWED_PEERS uses an interpolated, manifest-declared key",
    lambda: (
        not [
            name
            for name, svc in services.items()
            if "MTLS_ALLOWED_PEERS" in env_map(svc)
            # alt-butterfly-facade's :9443 listener is closed by default, so its
            # allowlist default (${ALT_BUTTERFLY_FACADE_MTLS_ALLOWED_PEERS:-}) is
            # intentionally empty and not declared in env_allowlists.
            and not (
                name == "alt-butterfly-facade"
                and env_map(svc)["MTLS_ALLOWED_PEERS"]
                == "${ALT_BUTTERFLY_FACADE_MTLS_ALLOWED_PEERS:-}"
            )
            and (
                (m := INTERP_DEFAULT.match(env_map(svc)["MTLS_ALLOWED_PEERS"])) is None
                or m.group("var") not in rules.allowlists
            )
        ]
    ),
)
check(
    "recap-worker MTLS_ALLOWED_PEERS uses a non-disabled manifest-declared allowlist with the required caller CNs",
    lambda: (
        (raw := env_map(services["recap-worker"]).get("MTLS_ALLOWED_PEERS", "")) != ""
        and (m := INTERP_DEFAULT.match(raw)) is not None
        and m.group("var") == "RECAP_WORKER_MTLS_ALLOWED_PEERS"
        and m.group("default") not in ("", "disabled")
        and m.group("var") in rules.allowlists
        and {
            "alt-backend",
            "search-indexer",
            "rag-orchestrator",
            "recap-evaluator",
            "recap-subworker",
        }.issubset(peers(services["recap-worker"]))
    ),
)
check(
    "env_allowlists require exactly the peers of every non-empty compose allowlist default",
    lambda: (
        {k: set(v) for k, v in rules.allowlists.items()}
        == {
            k: {p for d in ds for p in d.split(",") if p}
            for k, ds in defaults.items()
            if k.endswith("ALLOWED_PEERS") and any(d not in ("", "disabled") for d in ds)
        }
    ),
)
check(
    "retired_env keys are not interpolated by production compose",
    lambda: (
        not [
            k
            for k in rules.retired_keys()
            if re.search(r"\$\{" + re.escape(k) + r"\b", compose_text)
        ]
    ),
)
check(
    "deploy/host-prereqs.yaml retires caller and provider sovereign Bearer token env keys",
    lambda: (
        {
            "EVENT_AUTH",
            "EVENT_TOKEN",
            "EVENT_TOKEN_FILE",
            "RECAP_KNOWLEDGE_SOVEREIGN_AUTH",
            "RECAP_KNOWLEDGE_SOVEREIGN_TOKEN_FILE",
            "SOVEREIGN_BACKEND_TOKEN_FILE",
            "SOVEREIGN_DATAHUB_TOKEN_FILE",
            "SOVEREIGN_EVENT_AUTH",
            "SOVEREIGN_EVENT_AUTH_MODE",
            "SOVEREIGN_EVENT_TOKEN",
            "SOVEREIGN_EVENT_TOKEN_FILE",
            "SOVEREIGN_HARVESTER_TOKEN_FILE",
            "SOVEREIGN_OPERATOR_TOKEN",
            "SOVEREIGN_OPERATOR_TOKEN_FILE",
        }
        <= set(rules.retired_keys())
    ),
)
check(
    "every key a dead_env_values rule names is a compose `${VAR:-default}`",
    lambda: not [k for k in rules.named_dead_value_keys() if k not in defaults],
)
check(
    "no compose default trips a dead_env_values rule",
    lambda: (
        not [f for k, ds in defaults.items() for d in ds for f in overrides.evaluate({k: d}, rules)]
    ),
)
check(
    "deploy/host-prereqs.yaml retires MQHUB_AUTH_TOKEN and MQHUB_AUTH_TOKEN_FILE",
    lambda: {"MQHUB_AUTH_TOKEN", "MQHUB_AUTH_TOKEN_FILE"} <= set(rules.retired_keys()),
)
check(
    "deploy/host-prereqs.yaml rejects mq-hub:9500 and requires https for MQHUB_CONNECT_URL",
    lambda: (
        "MQHUB_CONNECT_URL" in rules.keys_for("https-only-upstream")
        and any(
            f.severity == "error" and f.key == "MQHUB_CONNECT_URL"
            for f in overrides.evaluate({"MQHUB_CONNECT_URL": "http://mq-hub:9500"}, rules)
        )
        and any(
            f.severity == "error" and f.key == "ANY_KEY"
            for f in overrides.evaluate({"ANY_KEY": "http://mq-hub:9500"}, rules)
        )
    ),
)

for template in (".env.template", ".env.example", "compose/.env.example"):
    values = overrides.parse_env_file((ROOT / template).read_text(encoding="utf-8"))
    sys.stdout.write(f"{template} does not override compose with dead values\n")
    check(
        f"{template} trips no deploy/host-prereqs.yaml env rule (scripts/check-env-overrides.py)",
        lambda values=values: overrides.evaluate(values, rules) == [],
    )
    if template == "compose/.env.example":
        continue
    check(
        f"{template} declares KRATOS_COOKIE_DOMAIN",
        lambda values=values: "KRATOS_COOKIE_DOMAIN" in values,
    )
    check(
        f"{template} declares every deploy/host-prereqs.yaml required_env key",
        lambda values=values: not [key for key in required_env if key not in values],
    )

sys.stdout.write("news-creator-backend runs llama-server by default; Ollama is an opt-in overlay\n")
inference = services["news-creator-backend"]
inference_env = env_map(inference)
check(
    "news-creator-backend builds the CUDA llama-server image",
    lambda: (
        inference["build"]["dockerfile"] == "Dockerfile.llamacpp"
        and inference["build"]["args"]["LLAMACPP_FLAVOR"] == "cuda"
    ),
)
check(
    "news-creator-backend keeps the GPU runtime and reservation",
    lambda: (
        inference.get("runtime") == "nvidia"
        and inference["deploy"]["resources"]["reservations"]["devices"][0]["driver"] == "nvidia"
    ),
)
check(
    "news-creator-backend serves the llama-server model volume, not the Ollama one",
    lambda: inference["volumes"] == ["news_creator_llamacpp_models:/models"],
)
check(
    "news-creator-backend has no Ollama chown hook",
    lambda: not inference.get("pre_start"),
)
check(
    "news-creator-backend health is llama-server's /health",
    lambda: "http://localhost:11435/health" in inference["healthcheck"]["test"],
)
check(
    "llama-server context, slots and alias come from the same knobs news-creator uses",
    lambda: (
        inference_env.get("LLM_NUM_CTX") == env_map(services["news-creator"]).get("LLM_NUM_CTX")
        and inference_env.get("LLAMA_PARALLEL")
        == env_map(services["news-creator"]).get("OLLAMA_NUM_PARALLEL")
        and inference_env.get("LLAMA_MODEL_ALIAS")
        == env_map(services["news-creator"]).get("LLM_MODEL")
    ),
)
check(
    "no Ollama setting is left on the llama-server container",
    lambda: not [k for k in inference_env if k.startswith("OLLAMA_")],
)
check(
    "news-creator-backend does not receive the host .env (llama-server needs only its own settings)",
    lambda: not inference.get("env_file"),
)
check(
    "news-creator's driver is pinned to llamacpp in the same render that picks the container kind",
    lambda: env_map(services["news-creator"]).get("LLM_BACKEND") == "llamacpp",
)
check(
    "production compose no longer reads NEWS_CREATOR_LLM_BACKEND from the host env",
    lambda: "NEWS_CREATOR_LLM_BACKEND" not in compose_text,
)
check(
    "the CUDA llama-server overlay is gone now that it is the default",
    lambda: not (ROOT / "compose" / "compose.llamacpp-cuda.yaml").exists(),
)

ollama_overlay_path = ROOT / "compose" / "compose.ollama.yaml"
check("compose/compose.ollama.yaml exists", ollama_overlay_path.is_file)
if ollama_overlay_path.is_file():
    ollama_overlay = load_yaml(ollama_overlay_path)["services"]
    ollama_backend = ollama_overlay.get("news-creator-backend", {})
    check(
        "the Ollama overlay builds the Ollama image",
        lambda: ollama_backend["build"]["dockerfile"] == "Dockerfile.backend",
    )
    check(
        "the Ollama overlay restores the Ollama model volume and its chown hook",
        lambda: (
            ollama_backend["volumes"] == ["news_creator_models:/home/ollama-user/.ollama"]
            and "chown -R 2000:2000 /home/ollama-user/.ollama"
            in " ".join(ollama_backend["pre_start"][0]["command"])
        ),
    )
    check(
        "the Ollama overlay restores Ollama's health endpoint",
        lambda: "http://localhost:11435/api/tags" in ollama_backend["healthcheck"]["test"],
    )
    check(
        "the Ollama overlay serves on the port generation-proxy targets",
        lambda: env_map(ollama_backend).get("OLLAMA_HOST") == "0.0.0.0:11435",
    )
    check(
        "the Ollama overlay switches news-creator's driver to ollama",
        lambda: env_map(ollama_overlay["news-creator"]).get("LLM_BACKEND") == "ollama",
    )

lkal_text = (ROOT / "deploy" / "desired-env.lkal").read_text(encoding="utf-8")
check(
    "deploy/desired-env.lkal no longer declares NEWS_CREATOR_LLM_BACKEND",
    lambda: "NEWS_CREATOR_LLM_BACKEND" not in lkal_text,
)
check(
    "deploy/host-prereqs.yaml no longer requires NEWS_CREATOR_LLM_BACKEND",
    lambda: "NEWS_CREATOR_LLM_BACKEND" not in required_env,
)
check(
    "deploy/host-prereqs.yaml retires NEWS_CREATOR_LLM_BACKEND so a leftover host value is flagged",
    lambda: "NEWS_CREATOR_LLM_BACKEND" in rules.retired_keys(),
)
for template in (".env.template", ".env.example"):
    check(
        f"{template} no longer declares NEWS_CREATOR_LLM_BACKEND",
        lambda template=template: (
            "NEWS_CREATOR_LLM_BACKEND"
            not in overrides.parse_env_file((ROOT / template).read_text(encoding="utf-8"))
        ),
    )

sys.stdout.write("llama-server model volume is seeded from outside the internal network\n")
seed_script = ROOT / "scripts" / "seed-llamacpp-models.sh"
entrypoint_text = (ROOT / "news-creator" / "entrypoint-llamacpp.sh").read_text(encoding="utf-8")


# Two GGUF URLs (model and MTP draft) and their two sha256 values.
PINNED_MODEL_REFS = 4


def pinned(text: str) -> set[str]:
    return set(re.findall(r"\b[0-9a-f]{64}\b", text)) | set(
        re.findall(r"https://huggingface\.co/\S+?\.gguf", text)
    )


check(
    "news-creator-backend sits only on the internal generation-raw-network, so it cannot download models itself",
    lambda: list(inference["networks"]) == ["generation-raw-network"],
)
check("scripts/seed-llamacpp-models.sh exists", seed_script.is_file)
check(
    "the seed script pins the same GGUF URLs and sha256 as the llama-server entrypoint",
    lambda: (
        pinned(seed_script.read_text(encoding="utf-8")) == pinned(entrypoint_text)
        and len(pinned(entrypoint_text)) == PINNED_MODEL_REFS
    ),
)

check(
    "knowledge-embedder-local sits only on an internal network, so it cannot download its model itself",
    lambda: (
        list(services["knowledge-embedder-local"]["networks"]) == ["embedding-raw-network"]
        and load_yaml(ROOT / "compose/rag.yaml")["networks"]["embedding-raw-network"]["internal"]
    ),
)
check(
    "scripts/seed-embedder-model.sh seeds the volume and the only model knowledge-embedder-local requires",
    lambda: (
        services["knowledge-embedder-local"]["volumes"]
        == ["knowledge_embedder_local_models:/home/ollama-user/.ollama"]
        and env_map(services["knowledge-embedder-local"])["EMBEDDING_MODELS"] == "bge-m3"
        and "knowledge_embedder_local_models"
        in (ROOT / "scripts/seed-embedder-model.sh").read_text(encoding="utf-8")
    ),
)

sys.stdout.write("quickstart defaults, Vulkan overlay, and news-creator HF cache (ADR-001070)\n")
check(
    "plecto-proxy admin port is loopback-bound and configurable via PLECTO_ADMIN_HOST_PORT",
    lambda: (
        "127.0.0.1:${PLECTO_ADMIN_HOST_PORT:-8080}:8080"
        in (services["plecto-proxy"].get("ports") or [])
    ),
)
check(
    "alt-frontend-sv ORIGIN defaults to http://localhost",
    lambda: effective(env_map(services["alt-frontend-sv"]).get("ORIGIN", "")) == "http://localhost",
)
check(
    "VAPID_SUBJECT defaults to mailto:ops@example.com in production compose",
    lambda: (
        defaults.get("VAPID_SUBJECT") == {"mailto:ops@example.com"}
        and effective(env_map(services["alt-notifier"]).get("VAPID_SUBJECT", ""))
        == "mailto:ops@example.com"
    ),
)
for template in (".env.template", ".env.example"):
    check(
        f"{template} documents VAPID_SUBJECT=mailto:ops@example.com",
        lambda template=template: (
            overrides.parse_env_file((ROOT / template).read_text(encoding="utf-8")).get(
                "VAPID_SUBJECT"
            )
            == "mailto:ops@example.com"
        ),
    )

base_yaml = load_yaml(ROOT / "compose" / "base.yaml")
check(
    "compose/base.yaml declares news_creator_hf_cache and news-creator mounts it at /home/appuser/.cache/huggingface",
    lambda: (
        "news_creator_hf_cache" in (base_yaml.get("volumes") or {})
        and "news_creator_hf_cache:/home/appuser/.cache/huggingface"
        in (services["news-creator"].get("volumes") or [])
    ),
)

ai_yaml_text = (ROOT / "compose" / "ai.yaml").read_text(encoding="utf-8")
check(
    "compose/ai.yaml has no stale Ollama/auto-download comments on llama-server",
    lambda: (
        "news-creator-backend (Ollama)" not in ai_yaml_text
        and "The entrypoint downloads the GGUF" not in ai_yaml_text
    ),
)

vulkan_overlay_path = ROOT / "compose" / "compose.llamacpp-vulkan.yaml"
check("compose/compose.llamacpp-vulkan.yaml exists", vulkan_overlay_path.is_file)
if vulkan_overlay_path.is_file():
    vulkan_raw = vulkan_overlay_path.read_text(encoding="utf-8")
    # Strip Compose YAML tags (!override) before safe_load for structural checks.
    vulkan_overlay = load_yaml(vulkan_overlay_path) if "!override" not in vulkan_raw else None
    if vulkan_overlay is None:
        import yaml as _yaml

        vulkan_overlay = _yaml.safe_load(vulkan_raw.replace("!override", ""))
    vulkan_backend = (vulkan_overlay.get("services") or {}).get("news-creator-backend", {})
    vulkan_env = env_map(vulkan_backend)
    check(
        "the Vulkan overlay switches news-creator-backend to vulkan-b12808 with /dev/dri and no NVIDIA env",
        lambda: (
            vulkan_backend.get("image") == "alt-news-creator-backend-llamacpp:vulkan-b12808"
            and vulkan_backend.get("build", {}).get("args", {}).get("LLAMACPP_FLAVOR") == "vulkan"
            and vulkan_backend.get("runtime") == "runc"
            and vulkan_backend.get("deploy") == {}
            and "/dev/dri:/dev/dri" in (vulkan_backend.get("devices") or [])
            and not any(k.startswith("NVIDIA_") for k in vulkan_env)
            and vulkan_env.get("LLM_NUM_CTX") == "${LLM_NUM_CTX:-12288}"
            and vulkan_env.get("LLAMA_PARALLEL") == "${OLLAMA_NUM_PARALLEL:-1}"
            and vulkan_env.get("LLAMA_MODEL_ALIAS") == "gemma4-e4b-12k"
            and "build: !override" in vulkan_raw
            and "deploy: !override {}" in vulkan_raw
            and "environment: !override" in vulkan_raw
        ),
    )

    def keeps_nvidia(name: str) -> bool:
        """Whether the merged service still asks Docker for an NVIDIA runtime or device."""
        layer = (vulkan_overlay.get("services") or {}).get(name, {})
        reservations = ((services[name].get("deploy") or {}).get("resources") or {}).get(
            "reservations"
        ) or {}
        reserved = any(d.get("driver") == "nvidia" for d in reservations.get("devices") or [])
        dropped = layer.get("deploy") == {} or (
            "reservations: !override {}" in vulkan_raw
            and ((layer.get("deploy") or {}).get("resources") or {}).get("reservations") == {}
        )
        runtime = layer.get("runtime", services[name].get("runtime"))
        return runtime == "nvidia" or (reserved and not dropped)

    check(
        "under the Vulkan overlay only the text-to-speech stack still needs NVIDIA",
        lambda: [name for name in services if keeps_nvidia(name)] == ["irodori-tts"],
    )

altctl_cfg = load_yaml(ROOT / ".altctl.yaml")
overlays = altctl_cfg.get("overlays") or []
check(
    ".altctl.yaml registers compose.llamacpp-vulkan.yaml and compose.ollama.yaml in overlays",
    lambda: "compose.llamacpp-vulkan.yaml" in overlays and "compose.ollama.yaml" in overlays,
)

auth_token_manager = services["auth-token-manager"]
auth_token_manager_env = env_map(auth_token_manager)
auth_token_manager_allow_env = {
    entry
    for arg in (auth_token_manager.get("healthcheck", {}).get("test") or [])
    if isinstance(arg, str) and arg.startswith("--allow-env=")
    for entry in arg.removeprefix("--allow-env=").split(",")
}
check(
    "auth-token-manager sets INOREADER_SYNC=${INOREADER_SYNC:-disabled} and allow-lists it in healthcheck",
    lambda: (
        auth_token_manager_env.get("INOREADER_SYNC") == "${INOREADER_SYNC:-disabled}"
        and "INOREADER_SYNC" in auth_token_manager_allow_env
    ),
)

sys.stdout.write("dead upstream config and plaintext fallbacks removed (ADR-001084)\n")
harvester = services["alt-harvester"]
harvester_env = env_map(harvester)
tag_generator = services["tag-generator"]
staging_services = load_yaml(ROOT / "compose" / "compose.staging.yaml")["services"]
check(
    "alt-backend carries no AUTH_HUB_URL (only alt-data-hub calls auth-hub)",
    lambda: "AUTH_HUB_URL" not in backend,
)
check(
    "alt-data-hub keeps AUTH_HUB_URL=https://auth-hub:9443",
    lambda: env_map(services["alt-data-hub"]).get("AUTH_HUB_URL") == "https://auth-hub:9443",
)
check(
    "alt-harvester carries no MQHUB_* env vars or mqhub_auth_token secret",
    lambda: (
        not any(k.startswith("MQHUB_") for k in harvester_env)
        and "mqhub_auth_token" not in (harvester.get("secrets") or [])
    ),
)
check(
    "pre-processor carries no BACKEND_API_URL or ALT_BACKEND_HOST plaintext fallback",
    lambda: (
        "BACKEND_API_URL" not in env_map(pre_processor)
        and "ALT_BACKEND_HOST" not in env_map(pre_processor)
        and env_map(pre_processor).get("BACKEND_API_MTLS_URL") == "https://alt-data-hub:9443"
    ),
)
check(
    "search-indexer carries no BACKEND_API_URL plaintext fallback",
    lambda: (
        "BACKEND_API_URL" not in env_map(search_indexer)
        and env_map(search_indexer).get("BACKEND_API_MTLS_URL") == "https://alt-data-hub:9443"
    ),
)
check(
    "tag-generator carries no BACKEND_API_URL plaintext fallback",
    lambda: (
        "BACKEND_API_URL" not in env_map(tag_generator)
        and env_map(tag_generator).get("BACKEND_API_MTLS_URL") == "https://alt-data-hub:9443"
    ),
)
check(
    "staging alt-backend carries no AUTH_HUB_URL or AUTH_HUB_MTLS_SERVER_NAME",
    lambda: (
        "AUTH_HUB_URL" not in env_map(staging_services["alt-backend"])
        and "AUTH_HUB_MTLS_SERVER_NAME" not in env_map(staging_services["alt-backend"])
    ),
)
check(
    "staging alt-harvester carries no MQHUB_* env vars or mqhub_auth_token secret",
    lambda: (
        not any(k.startswith("MQHUB_") for k in env_map(staging_services["alt-harvester"]))
        and "mqhub_auth_token" not in (staging_services["alt-harvester"].get("secrets") or [])
    ),
)
staging_search_indexer_env = env_map(staging_services["search-indexer"])
check(
    "staging search-indexer sets BACKEND_API_MTLS_URL and keeps BACKEND_API_URL equal to it",
    lambda: (
        bool(staging_search_indexer_env.get("BACKEND_API_MTLS_URL"))
        and staging_search_indexer_env.get("BACKEND_API_URL")
        == staging_search_indexer_env.get("BACKEND_API_MTLS_URL")
    ),
)
check(
    "staging tag-generator carries no BACKEND_API_URL and sets BACKEND_API_MTLS_URL",
    lambda: (
        "BACKEND_API_URL" not in env_map(staging_services["tag-generator"])
        and bool(env_map(staging_services["tag-generator"]).get("BACKEND_API_MTLS_URL"))
    ),
)
check(
    "deploy/host-prereqs.yaml retired_env has an entry with exactly ALT_BACKEND_HOST and BACKEND_API_URL",
    lambda: (
        any(sorted(r["keys"]) == ["ALT_BACKEND_HOST", "BACKEND_API_URL"] for r in rules.retired)
        and "AUTH_HUB_URL" not in rules.retired_keys()
        and "MQHUB_ENABLED" not in rules.retired_keys()
        and "MQHUB_CONNECT_URL" not in rules.retired_keys()
    ),
)

sys.stdout.write("fresh clone: .env.example on top of the compose defaults\n")

VARIABLE = re.compile(r"\$\{([A-Za-z_]\w*)(?:(:?)-([^{}]*))?\}")
URL_HOST = re.compile(r"[a-z]+://(?:[^@/\s]*@)?([A-Za-z0-9_.-]+)")

# Read only when the gate variable is non-empty.
GATED_URLS = {"MEILI_EMBEDDER_URL": "MEILI_HYBRID_EMBEDDER"}

# Peers quickstart does not start, and why the services it does start survive that.
OPTIONAL_PEERS = {
    "acolyte-orchestrator": "the BFF answers report requests with an error",
    "prometheus": "only the admin monitor panel reads it",
    "rag-orchestrator": "Augur is absent; the README tells how to register earlier articles",
    "rask-log-aggregator": "telemetry export is best effort",
    "recap-worker": "recap reads and the recap index poll fail on their own",
    "tts-speaker": "the BFF answers read-aloud requests with an error",
}


def dotenv(path: pathlib.Path) -> dict[str, str]:
    lines = (line.strip() for line in path.read_text(encoding="utf-8").splitlines())
    pairs = (line.partition("=") for line in lines if line and not line.startswith("#"))
    return {key: value for key, _, value in pairs}


def render(value: str, env: dict[str, str]) -> str:
    def substitute(m: re.Match[str]) -> str:
        name, colon, default = m.groups()
        current = env.get(name)
        if default is not None and (current is None or (colon and not current)):
            return default
        return current or ""

    while (rendered := VARIABLE.sub(substitute, value)) != value:
        value = rendered
    return value


def quickstart_services() -> dict[str, dict]:
    script = (ROOT / "quickstart.sh").read_text(encoding="utf-8")
    pending = [
        name
        for names in re.findall(r"^  run_cmd \./bin/altctl up (.+)$", script, flags=re.MULTILINE)
        for name in names.split()
    ]
    declared = load_yaml(ROOT / ".altctl.yaml")["stacks"]
    stacks: set[str] = set()
    while pending:
        name = pending.pop()
        if name not in stacks:
            stacks.add(name)
            pending += declared[name].get("depends_on") or []
    found: dict[str, dict] = {}
    for name in sorted(stacks):
        found.update(load_yaml(ROOT / "compose" / f"{name}.yaml").get("services") or {})
    return found


def reachable_names(svcs: dict[str, dict]) -> set[str]:
    names = {"localhost", "127.0.0.1"}
    for name, svc in svcs.items():
        names |= {name, str(svc.get("container_name", name))}
        networks = svc.get("networks")
        for net in networks.values() if isinstance(networks, dict) else ():
            names |= set((net or {}).get("aliases") or [])
    return names


def unanswered_hosts(svcs: dict[str, dict], env: dict[str, str]) -> set[str]:
    known = reachable_names(svcs)
    missing: set[str] = set()
    for svc in svcs.values():
        rendered = {key: render(value, env) for key, value in env_map(svc).items()}
        for key, value in rendered.items():
            if key in GATED_URLS and not rendered.get(GATED_URLS[key]):
                continue
            missing |= set(URL_HOST.findall(value)) - known
    return missing


fresh_env = dotenv(ROOT / ".env.example")
quickstart = quickstart_services()
check(
    "quickstart services depend on no peer outside their stacks beyond the documented optional ones",
    lambda: unanswered_hosts(quickstart, fresh_env) == set(OPTIONAL_PEERS),
)
check(
    "a fresh clone indexes articles without the embedder only the rag stack runs",
    lambda: (
        render(env_map(search_indexer)["MEILI_HYBRID_EMBEDDER"], fresh_env) == ""
        and "embedding-proxy" not in quickstart
    ),
)
check(
    "hybrid search stays on where the operator .env does not mention it",
    lambda: render(env_map(search_indexer)["MEILI_HYBRID_EMBEDDER"], {}) == "bge-m3",
)

frontend_env = env_map(services["alt-frontend-sv"])
check(
    "a fresh clone tells the frontend to hide features whose stack was never added",
    lambda: (
        render(frontend_env["OPTIONAL_STACKS"], fresh_env) == "detect"
        and {"acolyte-orchestrator", "rag-orchestrator", "recap-worker"}.isdisjoint(quickstart)
    ),
)
check(
    "every feature stays in the menu where the operator .env does not mention it",
    lambda: render(frontend_env["OPTIONAL_STACKS"], {}) == "all",
)

sys.stdout.write("fresh clone: the recap stack\n")

# These two stacks need artefacts the operator installs first (backup-restore runbook, README stack table).
OPERATOR_INSTALLED_BINDS = {"backup.yaml", "tts.yaml"}
INIT_DATA_DIR = re.compile(r'\{Name: "([^"]+)", Owner: "([^"]+)", Mode: "([^"]+)"\}')

recap_worker = services["recap-worker"]
recap_subworker = services["recap-subworker"]


def recap_worker_accepts(env: dict[str, str]) -> bool:
    """The two startup rejections in recap-worker/src/config.rs."""
    seen = {key: render(value, env) for key, value in env_map(recap_worker).items()}
    cards_ok = seen["RECAP_CARDS_JOB"] == "disabled" or seen["RECAP_CARDS_USER_ID"] != ""
    themes_ok = seen["RECAP_THEMES_ENABLED"] == "false" or seen["RECAP_KNOWLEDGE_EMIT"] == "true"
    return cards_ok and themes_ok


def guarded_binds() -> list[tuple[str, str, str]]:
    """(compose file, service, source) for every bind Compose refuses to create."""
    return [
        (path.name, name, volume["source"])
        for path in production_compose_files()
        for name, svc in (load_yaml(path).get("services") or {}).items()
        for volume in svc.get("volumes") or []
        if isinstance(volume, dict) and (volume.get("bind") or {}).get("create_host_path") is False
    ]


def dirs_init_must_create() -> dict[str, tuple[str, str]]:
    """{.alt-data name: (owner, mode)} that .env.example points host-prereqs entries at."""
    entries = load_yaml(MANIFEST)["host_paths"]
    defaults = {source for _, _, source in guarded_binds()}
    wanted: dict[str, tuple[str, str]] = {}
    for entry in entries:
        for source in defaults:
            if entry["env"] and "${" + str(entry["env"]) + ":" in source:
                target = pathlib.PurePosixPath(render(source, fresh_env))
                if target.parent.name == ".alt-data":
                    wanted[target.name] = (entry["owner"], entry["mode"])
    return wanted


check(
    "recap-worker accepts the .env.example job switches",
    lambda: recap_worker_accepts(fresh_env),
)
check(
    "recap-worker still refuses cards without a user id",
    lambda: not recap_worker_accepts({**fresh_env, "RECAP_CARDS_JOB": "enabled"}),
)
check(
    "cards and themes stay on where the operator .env does not mention them",
    lambda: (
        render(env_map(recap_worker)["RECAP_CARDS_JOB"], {}) == "enabled"
        and render(env_map(recap_worker)["RECAP_THEMES_ENABLED"], {}) == "true"
    ),
)
check(
    "recap-worker starts without a Hugging Face token on a fresh clone only",
    lambda: (
        render(env_map(recap_worker)["TOKEN_COUNTER_ALLOW_DUMMY_FALLBACK"], fresh_env) == "true"
        and render(env_map(recap_worker)["TOKEN_COUNTER_ALLOW_DUMMY_FALLBACK"], {}) == "false"
    ),
)
check(
    "recap-subworker reports the embedding model Topic Cards and Themes require",
    lambda: (
        render(env_map(recap_subworker)["RECAP_SUBWORKER_MODEL_BACKEND"], fresh_env)
        == "ollama-remote"
        and render(env_map(recap_subworker)["RECAP_SUBWORKER_OLLAMA_EMBED_MODEL"], fresh_env)
        == "bge-m3"
    ),
)
check(
    "every bind Compose refuses to create points inside a fresh clone",
    lambda: (
        [
            bind
            for bind in guarded_binds()
            if bind[0] not in OPERATOR_INSTALLED_BINDS
            and not render(bind[2], fresh_env).startswith(("../", "/var/run/docker.sock"))
        ]
        == []
    ),
)
check(
    "altctl init creates exactly those directories with the owner and mode the images need",
    lambda: (
        dirs_init_must_create()
        == {
            name: (owner, mode)
            for name, owner, mode in INIT_DATA_DIR.findall(
                (ROOT / "altctl/internal/setup/datadir.go").read_text(encoding="utf-8")
            )
        }
    ),
)

sys.stdout.write("step-ca keeps the CA password out of its log\n")

STEP_CA_CMD = (
    "/usr/local/bin/step-ca --password-file /home/step/secrets/password /home/step/config/ca.json"
)
# Stands in for the image's /entrypoint.sh, which prints the password when it creates the CA.
FAKE_STEP_CA_ENTRYPOINT = """
echo "entrypoint $*" >> "$ROOT/calls"
if [ ! -f "$ROOT/home/step/config/ca.json" ]; then
  [ -z "$INIT_FAILS" ] || exit 3
  echo "Your CA administrative password is: hunter2"
  touch "$ROOT/home/step/config/ca.json"
fi
[ "$1" = true ] || echo "serving $*"
"""


def start_step_ca(*, existing_ca: bool, init_fails: bool = False) -> tuple[int, str, list[str]]:
    """Runs what Compose starts, with the image's entrypoint script replaced; (rc, stdout, calls)."""
    svc = services["step-ca"]
    argv = [*(svc.get("entrypoint") or ["/bin/bash", "/entrypoint.sh"])]
    argv += svc.get("command") or STEP_CA_CMD.split()
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        (root / "home/step/config").mkdir(parents=True)
        (root / "entrypoint.sh").write_text(FAKE_STEP_CA_ENTRYPOINT, encoding="utf-8")
        if existing_ca:
            (root / "home/step/config/ca.json").touch()
        local = [
            arg.replace("/entrypoint.sh", f"{root}/entrypoint.sh").replace(
                "[ -f /home/step", f"[ -f {root}/home/step"
            )
            for arg in argv
        ]
        env = {"PATH": "/usr/bin:/bin", "ROOT": tmp, "INIT_FAILS": "1" if init_fails else ""}
        done = subprocess.run(
            ["/bin/bash"],
            input=shlex.join(local),
            capture_output=True,
            text=True,
            check=False,
            env=env,
        )
        calls = (root / "calls").read_text(encoding="utf-8").splitlines()
        return done.returncode, done.stdout, calls


check(
    "the first start creates the CA and serves without printing the password",
    lambda: (
        start_step_ca(existing_ca=False)
        == (0, f"serving {STEP_CA_CMD}\n", ["entrypoint true", f"entrypoint {STEP_CA_CMD}"])
    ),
)
check(
    "an existing CA starts with the image's own command and no extra step",
    lambda: (
        start_step_ca(existing_ca=True)
        == (0, f"serving {STEP_CA_CMD}\n", [f"entrypoint {STEP_CA_CMD}"])
    ),
)
check(
    "a failed CA creation stops the container instead of serving",
    lambda: start_step_ca(existing_ca=False, init_fails=True)[0::2] == (3, ["entrypoint true"]),
)

sys.stdout.write(f"\n{RESULTS.passed} passed, {RESULTS.failed} failed\n")
sys.exit(1 if RESULTS.failed else 0)
