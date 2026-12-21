"""Offline trigger and idempotent-publication tests; no live API calls."""
import copy
import importlib.util
from pathlib import Path
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("revisit", HERE / "revisit.py")
revisit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(revisit)
RUN = "https://github.com/Wayfare-labs/wayfare/actions/runs/123"


class FakeAPI:
    def __init__(self, issues=()):
        self.issues = copy.deepcopy(list(issues))
        self.writes = []
        self.pages = []

    def request(self, method, path, payload=None):
        if method == "GET":
            page = int(path.rsplit("=", 1)[1])
            self.pages.append(page)
            return copy.deepcopy(self.issues[(page - 1) * 100:page * 100])
        self.writes.append((method, path, payload))
        if method == "POST":
            item = dict(payload, number=len(self.issues) + 1, state="open")
            self.issues.append(item)
            return item
        number = int(path.rsplit("/", 1)[1])
        item = next(issue for issue in self.issues if issue["number"] == number)
        item.update(payload)
        return item


class RevisitTests(unittest.TestCase):
    def setUp(self):
        recorded = HERE / "2026-11-23"
        self.capture = revisit.load(recorded / "liquidity.json")
        self.after = revisit.load(recorded / "liquidity-after.json")
        self.analysis = revisit.load(recorded / "analysis.json")
        self.baseline = copy.deepcopy(self.capture)

    def report(self):
        return revisit.evaluate(self.capture, self.after, self.analysis, self.baseline)

    def triggered(self):
        self.after["sac_deployment"]["NGNT"]["deployed"] = True
        return self.report()

    def test_recorded_capture_has_no_trigger(self):
        self.assertEqual(self.report()["triggers"], [])
        self.assertEqual(self.report()["router_review"]["split_support"], "unconfirmed")

    def test_reserve_trigger_compares_exact_decimals_and_not_equality(self):
        pair = self.analysis["reserves"]["NGNC"]["usdc_pair"]
        pair.update(soroban="9007199254740993.0000001", classic="9007199254740993.0000000")
        self.assertEqual(len(self.report()["triggers"]), 1)
        pair["soroban"] = pair["classic"]
        self.assertEqual(self.report()["triggers"], [])

    def test_both_reserve_counters_are_watched(self):
        self.analysis["reserves"]["NGNC"]["xlm_pair"].update(soroban="2", classic="1")
        self.assertIn("against XLM", self.report()["triggers"][0])

    def test_every_sac_is_watched_in_both_captures(self):
        for code in ("NGNT", "GHSC", "KESC"):
            for document in (self.capture, self.after):
                with self.subTest(code=code, document=document["started_at"]):
                    document["sac_deployment"][code]["deployed"] = True
                    self.assertIn(code, " ".join(self.report()["triggers"]))
                    document["sac_deployment"][code]["deployed"] = False

    def test_router_executable_change_requires_review_not_capability_claim(self):
        self.after["soroswap_aggregator"]["wasm_hash"] = "a" * 64
        report = self.report()
        self.assertTrue(report["router_review"]["changed"])
        self.assertIn("UNCONFIRMED", report["triggers"][0])
        self.assertIn("does not establish", revisit.render_issue(report, RUN))

    def test_router_adapter_addition_replacement_and_removal_trigger(self):
        for adapters in ({"4": "CNEW"}, {"1": "CREPLACED"}, {"0": "CONLY"}):
            with self.subTest(adapters=adapters):
                self.after["soroswap_aggregator"]["adapters"] = adapters
                self.assertTrue(self.report()["router_review"]["changed"])

    def test_incomplete_or_missing_data_never_becomes_no_trigger(self):
        self.capture["classic"]["NGNC"]["offers_complete"] = False
        with self.assertRaises(ValueError):
            self.report()
        self.capture["classic"]["NGNC"]["offers_complete"] = True
        del self.after["sac_deployment"]["NGNT"]["deployed"]
        with self.assertRaises(KeyError):
            self.report()

    def test_invalid_amounts_fail_closed(self):
        for value in ("NaN", "Infinity", "-1", 2.0, "not-an-amount"):
            with self.subTest(value=value):
                self.analysis["reserves"]["NGNC"]["usdc_pair"]["classic"] = value
                with self.assertRaises(ValueError):
                    self.report()

    def test_no_trigger_makes_no_issue_api_calls(self):
        api = FakeAPI()
        self.assertEqual(revisit.publish(self.report(), api, RUN), "no-trigger")
        self.assertEqual(api.pages, [])
        self.assertEqual(api.writes, [])

    def test_repeated_alert_reuses_one_issue_and_identical_run_does_not_edit(self):
        api = FakeAPI()
        report = self.triggered()
        self.assertEqual(revisit.publish(report, api, RUN), "create")
        self.assertEqual(revisit.publish(report, api, RUN), "unchanged")
        self.assertEqual(revisit.publish(report, api, RUN + "4"), "update")
        self.assertEqual(len(api.issues), 1)
        self.assertEqual([entry[0] for entry in api.writes], ["POST", "PATCH"])

    def test_finds_closed_issue_after_first_page_and_ignores_prs(self):
        issues = [{"number": n + 1, "body": "unrelated", "state": "open"} for n in range(100)]
        issues[0].update(body=revisit.MARKER, pull_request={})
        issues.append({"number": 101, "body": revisit.MARKER, "title": "edited title", "state": "closed"})
        api = FakeAPI(issues)
        self.assertEqual(revisit.publish(self.triggered(), api, RUN), "update")
        self.assertEqual(api.pages, [1, 2])
        self.assertEqual(api.writes[0][1], "/issues/101")
        self.assertEqual(api.issues[-1]["state"], "open")

    def test_issue_api_rejects_missing_token_or_invalid_repository(self):
        with self.assertRaises(ValueError):
            revisit.GitHubAPI("Wayfare-labs/wayfare", "")
        with self.assertRaises(ValueError):
            revisit.GitHubAPI("https://evil.example/path", "fake-token")


if __name__ == "__main__":
    unittest.main()
