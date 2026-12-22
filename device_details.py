"""Validate optional inventory fields while accepting reports from older agents."""
import ipaddress
import math


TEXT_FIELDS = (
    "hostname", "manufacturer", "model", "serial", "architecture", "cpu_model", "agent_version",
    "board_manufacturer", "board_model", "bios_version", "logged_user", "domain",
)
NUMBER_FIELDS = (
    "cpu_cores", "cpu_threads", "cpu_mhz", "memory_total", "memory_used", "uptime_seconds", "boot_time",
    "memory_slots", "memory_available", "memory_cached", "commit_limit", "commit_used",
    "process_count", "thread_count", "handle_count", "current_mhz", "disk_active", "disk_read_rate", "disk_write_rate",
)


def short_text(value, limit=256):
    if not isinstance(value, str) or len(value) > limit:
        raise ValueError("Invalid inventory text")
    return value


def positive_number(value):
    if type(value) not in (int, float) or (type(value) == float and not math.isfinite(value)) or not 0 <= value <= 2**64 - 1:
        raise ValueError("Invalid inventory number")
    return value


def boolean(value):
    if type(value) is not bool:
        raise ValueError("Invalid boolean")
    return value


OBJECT_LISTS = {
    "memory_modules": (
        {"slot": short_text, "bank": short_text, "capacity": positive_number, "speed": positive_number,
         "configured_speed": positive_number, "type": short_text, "manufacturer": short_text,
         "part_number": short_text, "serial": short_text}, 64,
    ),
    "processors": (
        {"name": short_text, "socket": short_text, "cores": positive_number, "threads": positive_number,
         "max_mhz": positive_number, "l2_kb": positive_number, "l3_kb": positive_number,
         "virtualization_enabled": boolean}, 16,
    ),
    "physical_disks": (
        {"index": positive_number, "model": short_text, "serial": short_text, "capacity": positive_number,
         "firmware": short_text, "interface": short_text, "media_type": short_text, "bus_type": short_text,
         "health": short_text, "status": short_text, "partitions": positive_number}, 64,
    ),
    "graphics": (
        {"name": short_text, "driver": short_text, "width": positive_number, "height": positive_number,
         "refresh_hz": positive_number}, 16,
    ),
    "processes": (
        {"pid": positive_number, "name": short_text, "threads": positive_number,
         "working_set": positive_number, "private_bytes": positive_number, "cpu": positive_number}, 40,
    ),
    "applications": (
        {"name": short_text, "count": positive_number, "working_set": positive_number,
         "private_bytes": positive_number, "cpu": positive_number}, 256,
    ),
}


def read_details(details):
    if not isinstance(details, dict):
        raise ValueError("Invalid device details")
    result = {}
    for field in ("assist_enabled", "wake_enabled"):
        if field in details:
            result[field] = boolean(details[field])
    if "rdp" in details:
        rdp = details["rdp"]
        if not isinstance(rdp, dict) or type(rdp.get("port")) is not int or not 1 <= rdp["port"] <= 65535:
            raise ValueError("Invalid Windows Remote Desktop port")
        result["rdp"] = {"enabled": boolean(rdp.get("enabled")), "port": rdp["port"],
                         "listening": boolean(rdp.get("listening"))}
    for field in TEXT_FIELDS:
        if field in details:
            result[field] = short_text(details[field])
    for field in NUMBER_FIELDS:
        if field in details:
            result[field] = positive_number(details[field])
    if result.get("disk_active", 0) > 100:
        raise ValueError("Invalid disk activity")
    for name, (fields, limit) in OBJECT_LISTS.items():
        if name not in details:
            continue
        items = details[name]
        if not isinstance(items, list) or len(items) > limit:
            raise ValueError("Invalid inventory list")
        result[name] = []
        for item in items:
            if not isinstance(item, dict):
                raise ValueError("Invalid inventory item")
            parsed = {key: convert(item[key]) for key, convert in fields.items() if key in item}
            if parsed.get("cpu", 0) > 100:
                raise ValueError("Invalid process CPU usage")
            result[name].append(parsed)
    if "cpu_usage" in details:
        values = details["cpu_usage"]
        if not isinstance(values, list) or len(values) > 1024:
            raise ValueError("Invalid logical processor usage")
        result["cpu_usage"] = [positive_number(value) for value in values]
        if any(value > 100 for value in values):
            raise ValueError("Invalid logical processor usage")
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
            stats = {key: positive_number(network[key]) for key in (
                "speed_mbps", "received_bytes", "sent_bytes", "receive_rate", "send_rate", "receive_errors", "send_errors"
            ) if key in network}
            result["networks"].append({
                **stats,
                "name": short_text(network.get("name", "")),
                "mac": short_text(network.get("mac", "")),
                "ipv4": [str(ipaddress.IPv4Address(short_text(address, 64))) for address in addresses],
            })
    return result
