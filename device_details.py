"""Validate optional inventory fields while accepting reports from older agents."""
import ipaddress
import math


TEXT_FIELDS = (
    "hostname", "manufacturer", "model", "serial", "architecture", "cpu_model", "agent_version",
)
NUMBER_FIELDS = (
    "cpu_cores", "cpu_threads", "cpu_mhz", "memory_total", "memory_used", "uptime_seconds", "boot_time",
)


def short_text(value, limit=256):
    if not isinstance(value, str) or len(value) > limit:
        raise ValueError("Invalid inventory text")
    return value


def positive_number(value):
    if type(value) not in (int, float) or (type(value) == float and not math.isfinite(value)) or not 0 <= value <= 2**64 - 1:
        raise ValueError("Invalid inventory number")
    return value


def read_details(details):
    if not isinstance(details, dict):
        raise ValueError("Invalid device details")
    result = {}
    for field in TEXT_FIELDS:
        if field in details:
            result[field] = short_text(details[field])
    for field in NUMBER_FIELDS:
        if field in details:
            result[field] = positive_number(details[field])
    if "gpus" in details:
        if not isinstance(details["gpus"], list) or len(details["gpus"]) > 16:
            raise ValueError("Invalid GPU list")
        result["gpus"] = [short_text(name) for name in details["gpus"]]
    if "disks" in details:
        if not isinstance(details["disks"], list) or len(details["disks"]) > 32:
            raise ValueError("Invalid disk list")
        result["disks"] = []
        for disk in details["disks"]:
            if not isinstance(disk, dict):
                raise ValueError("Invalid disk")
            item = {"path": short_text(disk.get("path"))}
            item.update({key: short_text(disk[key]) for key in ("label", "fstype") if key in disk})
            for key in ("total_bytes", "free_bytes", "used_percent"):
                if key not in disk:
                    raise ValueError("Missing disk usage")
                item[key] = positive_number(disk[key])
            if item.get("used_percent", 0) > 100 or item.get("free_bytes", 0) > item.get("total_bytes", 0):
                raise ValueError("Invalid disk usage")
            result["disks"].append(item)
    if "networks" in details:
        if not isinstance(details["networks"], list) or len(details["networks"]) > 64:
            raise ValueError("Invalid network list")
        result["networks"] = []
        for network in details["networks"]:
            if not isinstance(network, dict):
                raise ValueError("Invalid network")
            addresses = network.get("ipv4", [])
            if not isinstance(addresses, list) or len(addresses) > 16:
                raise ValueError("Invalid IP list")
            result["networks"].append({
                "name": short_text(network.get("name", "")),
                "mac": short_text(network.get("mac", "")),
                "ipv4": [str(ipaddress.IPv4Address(short_text(address, 64))) for address in addresses],
            })
    return result
