import unittest

from benchmark_costs import price_group, price_row, sum_codex_usage


class BenchmarkCostsTest(unittest.TestCase):
    def test_claude_ttl_breakdown_and_archived_range(self):
        row = dict(models=["claude-sonnet-5-5"], input_tokens=100, output_tokens=20,
                   cache_read_input_tokens=500, cache_creation_input_tokens=200)
        archived = price_row(row)
        self.assertEqual((archived["min_usd"], archived["max_usd"]), (0.00095, 0.00125))
        measured = price_row(dict(row, ephemeral_5m_input_tokens=100, ephemeral_1h_input_tokens=100))
        self.assertEqual((measured["min_usd"], measured["max_usd"]), (0.0011, 0.0011))
        self.assertEqual(price_row(dict(row, ephemeral_5m_input_tokens=201))["status"], "inconsistent_usage")

    def test_ttl_5m_reprices_all_writes_at_the_short_rate(self):
        row = dict(models=["claude-sonnet-5-5"], input_tokens=100, output_tokens=20,
                   cache_read_input_tokens=500, cache_creation_input_tokens=200,
                   ephemeral_5m_input_tokens=100, ephemeral_1h_input_tokens=100)
        five = price_row(row, ttl="5m")
        self.assertEqual((five["min_usd"], five["max_usd"]), (0.00095, 0.00095))
        self.assertEqual(price_group([row], ttl="5m")["min_usd"], 0.00095)
        self.assertEqual(price_row(row)["min_usd"], 0.0011)

    def test_openai_does_not_double_charge_inclusive_writes(self):
        row = dict(model="gpt-6.2-sol", input_tokens=1000, cached_input_tokens=200, output_tokens=20)
        archived = price_row(row)
        self.assertEqual((archived["min_usd"], archived["max_usd"]), (0.00182, 0.00422))
        measured = price_row(dict(row, cache_write_tokens=300, cache_write_30m_tokens=200, cache_write_12h_tokens=100))
        self.assertEqual((measured["min_usd"], measured["max_usd"]), (0.00222, 0.00222))
        self.assertEqual(price_row(dict(row, model="gpt-5.4"))["min_usd"], 0.00235)

    def test_failed_and_simulated_attempts_stay_unpriced(self):
        missing = dict(model="gpt-6.2-sol", input_tokens=0, cached_input_tokens=0, output_tokens=0, returncode=1)
        self.assertEqual(price_row(missing)["status"], "missing_usage")
        self.assertEqual(price_row(dict(missing, simulated=True))["status"], "simulated")
        self.assertIsNone(price_group([missing])["min_usd"])
        self.assertIsNone(sum_codex_usage([{"cache_write_tokens": 0}, {}])["cache_write_tokens"])
        self.assertEqual(sum_codex_usage([{"cache_write_tokens": 0}])["cache_write_tokens"], 0)


if __name__ == "__main__":
    unittest.main()
