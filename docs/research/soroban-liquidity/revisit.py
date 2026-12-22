"""Evaluate recorded revisit triggers and maintain one GitHub review issue.

Evaluation is offline. Publication is a separate explicit mode, used only by
trusted scheduled/manual workflow runs; no transaction is signed or submitted.
"""
import argparse
from decimal import Decimal, InvalidOperation
import json
import os
from pathlib import Path
import re
import urllib.error
import urllib.request

MARKER = "<!-- wayfare:soroban-liquidity-revisit:v1 -->"
TITLE = "research: revisit Soroban liquidity evidence"
HERE = Path(__file__).resolve().parent


def load(path):
    with Path(path).open(encoding="utf-8") as stream:
        return json.load(stream)


def amount(value):
    if not isinstance(value, str):
        raise ValueError("reserve amounts must be decimal strings")
    try:
        result = Decimal(value)
    except InvalidOperation as error:
        raise ValueError("invalid reserve amount") from error
    if not result.is_finite() or result < 0:
        raise ValueError("reserve amounts must be finite and non-negative")
    return result


def router_state(capture):
    router = capture["soroswap_aggregator"]
    wasm = router["wasm_hash"]
    adapters = router["adapters"]
    if not isinstance(wasm, str) or not re.fullmatch(r"[0-9a-f]{64}", wasm):
        raise ValueError("missing or malformed captured router executable hash")
    if not isinstance(adapters, dict) or not adapters or any(
        not isinstance(key, str) or not isinstance(value, str) or not value
        for key, value in adapters.items()
    ):
        raise ValueError("missing or malformed captured router adapters")
    return {"wasm_hash": wasm, "adapters": adapters}


def evaluate(capture, after, analysis, baseline):
    """Use the capture's existing reserve comparison; never infer router capability."""
    for document in (capture, after):
        classic = document["classic"]["NGNC"]
        if classic.get("pools_complete") is not True or classic.get("offers_complete") is not True:
            raise ValueError("incomplete classic NGNC capture cannot establish a comparison")
        for field in ("started_at", "finished_at"):
            if not isinstance(document[field], str) or not document[field]:
                raise ValueError("capture timestamps are required")
    triggers = []
    comparisons = {}
    for counter in ("USDC", "XLM"):
        pair = analysis["reserves"]["NGNC"][counter.lower() + "_pair"]
        soroban, classic = amount(pair["soroban"]), amount(pair["classic"])
        comparisons[counter] = {"soroban": str(soroban), "classic": str(classic)}
        if soroban > classic:
            triggers.append("NGNC reserve against %s: Soroban %s exceeds classic %s NGNC."
                            % (counter, soroban, classic))
    deployment = {}
    for code in ("NGNT", "GHSC", "KESC"):
        observations = [document["sac_deployment"][code] for document in (capture, after)]
        if any(type(item["deployed"]) is not bool for item in observations):
            raise ValueError("SAC deployment must be an observed boolean, not an absent result")
        deployment[code] = any(item["deployed"] for item in observations)
        if deployment[code]:
            triggers.append("A capture observed a deployed Stellar Asset Contract for %s." % code)
    expected = router_state(baseline)
    routers = [router_state(document) for document in (capture, after)]
    changed = any(router != expected for router in routers)
    if changed:
        triggers.append("Captured Soroswap router code or adapters changed from the recorded baseline. "
                        "Review classic/Soroban split routing; split support is UNCONFIRMED.")
    return {
        "capture_started_at": capture["started_at"],
        "capture_finished_at": after["finished_at"],
        "sources": capture["sources"],
        "triggers": triggers,
        "ngnc_reserves": comparisons,
        "sac_deployment_observed": deployment,
        "router_review": {
            "changed": changed, "split_support": "unconfirmed",
            "baseline": expected, "observed": routers,
        },
    }


def render_issue(report, run_url):
    if not run_url.startswith("https://github.com/"):
        raise ValueError("a GitHub workflow run URL is required")
    lines = [MARKER, "One or more recorded revisit triggers hold.", "",
             "Capture window: `%s` to `%s`." %
             (report["capture_started_at"], report["capture_finished_at"]),
             "Evidence and raw capture artifacts: " + run_url, "", "## Observations", ""]
    lines.extend("- " + item for item in report["triggers"])
    lines.extend(["", "## Captured router scope", "",
                  "Only the Soroswap router code/adapters already enumerated by the capture are watched.",
                  "A change requests review; it does not establish classic/Soroban split support or",
                  "discover every new third-party router. Split support remains **unconfirmed**.", "",
                  "The split-probe's hypothetical allocation is not evidence of a deployed router.", "",
                  "## Recorded comparison", "", "```json",
                  json.dumps({key: report[key] for key in ("ngnc_reserves", "sac_deployment_observed", "router_review", "sources")}, indent=2),
                  "```", "", "Re-run the research and update its decision after reviewing this evidence.",
                  "This standing issue is reused, including after closure; duplicate alerts are not opened."])
    return "\n".join(lines) + "\n"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class GitHubAPI:
    def __init__(self, repo, token):
        if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repo):
            raise ValueError("repo must be owner/name")
        if not token:
            raise ValueError("GITHUB_TOKEN is required for issue publication")
        self.repo, self.token = repo, token
        self.opener = urllib.request.build_opener(NoRedirect())

    def request(self, method, path, payload=None):
        data = None if payload is None else json.dumps(payload).encode("utf-8")
        req = urllib.request.Request(
            "https://api.github.com/repos/" + self.repo + path, data=data, method=method,
            headers={"Authorization": "Bearer " + self.token, "Accept": "application/vnd.github+json",
                     "X-GitHub-Api-Version": "2022-11-28", "Content-Type": "application/json",
                     "User-Agent": "wayfare-soroban-revisit"})
        try:
            with self.opener.open(req, timeout=30) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            # Neither a token nor the response body belongs in workflow logs.
            raise RuntimeError("GitHub issue request failed with HTTP %d" % error.code) from None


def publish(report, api, run_url):
    """Return create/update/unchanged/no-trigger; pagination includes closed issues."""
    if not report["triggers"]:
        return "no-trigger"
    body = render_issue(report, run_url)
    matches = []
    page = 1
    while True:
        issues = api.request("GET", "/issues?state=all&per_page=100&page=%d" % page)
        if not isinstance(issues, list):
            raise ValueError("GitHub issue list was not an array")
        matches.extend(issue for issue in issues if "pull_request" not in issue and
                       MARKER in (issue.get("body") or ""))
        if len(issues) < 100:
            break
        page += 1
    if matches:
        issue = min(matches, key=lambda item: item["number"])
        if issue.get("body") == body and issue.get("title") == TITLE and issue.get("state") == "open":
            return "unchanged"
        api.request("PATCH", "/issues/%d" % issue["number"], {"title": TITLE, "body": body, "state": "open"})
        return "update"
    api.request("POST", "/issues", {"title": TITLE, "body": body})
    return "create"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture", nargs="?", type=Path)
    parser.add_argument("--baseline", type=Path, default=HERE / "2026-11-23/liquidity.json")
    parser.add_argument("--output", type=Path)
    parser.add_argument("--publish-report", type=Path)
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--run-url", default="")
    args = parser.parse_args()
    if args.publish_report:
        if args.capture or args.output:
            parser.error("publication cannot also run evaluation")
        report = load(args.publish_report)
        print(publish(report, GitHubAPI(args.repo, os.environ.get("GITHUB_TOKEN", "")), args.run_url))
        return
    if not args.capture:
        parser.error("a capture directory is required for offline evaluation")
    report = evaluate(load(args.capture / "liquidity.json"), load(args.capture / "liquidity-after.json"),
                      load(args.capture / "analysis.json"), load(args.baseline))
    text = json.dumps(report, indent=2, allow_nan=False) + "\n"
    if args.output:
        args.output.write_text(text, encoding="utf-8")
    else:
        print(text, end="")


if __name__ == "__main__":
    main()
