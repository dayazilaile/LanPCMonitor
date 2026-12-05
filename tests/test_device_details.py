import copy
import unittest

from server import read_report, read_sample


class DeviceDetailsTests(unittest.TestCase):
    def setUp(self):
        self.report = dict(id="pc", name="Test", os="Windows", cpu=10, memory=20, disk=30)
        self.details = {
            "hostname": "pc", "cpu_model": "Test processor", "cpu_cores": 4, "cpu_threads": 8,
            "memory_total": 16000, "memory_used": 8000, "uptime_seconds": 120, "agent_version": "0.2.0",
            "disks": [{"path": "C:\\", "total_bytes": 10000, "free_bytes": 6000, "used_percent": 40}],
            "networks": [{"name": "Ethernet", "mac": "00:11:22:33:44:55", "ipv4": ["192.168.1.20"]}],
        }

    def test_legacy_report_and_new_samples(self):
        self.assertEqual(read_report(self.report), self.report)
        record = {**self.report, "sample_id": "sample", "sampled_at": 1000, "details": self.details}
        self.assertEqual(read_sample(record)["details"], self.details)

    def test_invalid_details_are_rejected(self):
        invalid = []
        details = copy.deepcopy(self.details)
        details["networks"][0]["ipv4"] = ["127.0.0.1\r\nfull address:s:attacker"]
        invalid.append(details)
        details = copy.deepcopy(self.details)
        details["memory_total"] = float("nan")
        invalid.append(details)
        details = copy.deepcopy(self.details)
        details["disks"][0]["used_percent"] = 101
        invalid.append(details)
        details = copy.deepcopy(self.details)
        details["disks"][0].pop("used_percent")
        invalid.append(details)
        details = copy.deepcopy(self.details)
        details["disks"] = [{}]
        invalid.append(details)
        for details in invalid:
            with self.subTest(details=details):
                with self.assertRaises(ValueError):
                    read_report({**self.report, "details": details})


if __name__ == "__main__":
    unittest.main()
