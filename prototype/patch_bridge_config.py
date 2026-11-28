"""Point a freshly generated mautrix-whatsapp config.yaml at the local Synapse.

  python patch_bridge_config.py .state/wa/config.yaml sandbox.local claude
"""
import sys, yaml

path, domain, admin = sys.argv[1], sys.argv[2], sys.argv[3]
c = yaml.safe_load(open(path))
c["bridge"]["permissions"] = {"*": "relay", domain: "user", f"@{admin}:{domain}": "admin"}
c["database"].update(type="sqlite3-fk-wal", uri="file:wa.db?_txlock=immediate")
c["homeserver"].update(address="http://127.0.0.1:8008", domain=domain)
c["appservice"].update(address="http://127.0.0.1:29318", hostname="127.0.0.1", port=29318, public_address=None)
yaml.safe_dump(c, open(path, "w"), sort_keys=False)
print(f"patched {path}")
