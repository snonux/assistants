"""Keep the offline install's container boundaries in step with the chart."""
import os
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1] / "deploy" / "quadlet"


def values(name, key):
    lines = (ROOT / ("assistants-" + name + ".container")).read_text().splitlines()
    return [line.split("=", 1)[1] for line in lines if line.startswith(key + "=")]


class QuadletTest(unittest.TestCase):
    def test_target_matches_installed_containers(self):
        target = (ROOT / "assistants.target").read_text().splitlines()
        wants = next(line for line in target if line.startswith("Wants="))
        self.assertCountEqual(wants.removeprefix("Wants=").split(),
                              [p.stem + ".service" for p in ROOT.glob("*.container")])
        ports = [line for p in ROOT.iterdir() for line in p.read_text().splitlines()
                 if line.startswith("PublishPort=")]
        self.assertEqual(ports, ["PublishPort=127.0.0.1:18480:8080"])

    def test_isolation(self):
        for name in ("agent", "server", "browserd", "search"):
            self.assertEqual(values(name, "DropCapability"), ["ALL"])
            self.assertEqual(values(name, "NoNewPrivileges"), ["true"])
            self.assertEqual(values(name, "Pull"), ["never"])
            self.assertEqual(values(name, "PartOf"), ["assistants.target"])
            self.assertIn("assistants-fence.service", values(name, "Requires"))
        self.assertEqual(values("agent", "AddCapability"), ["SETUID", "SETGID"])
        self.assertEqual(values("agent", "Secret"), [])
        self.assertEqual(values("agent", "Environment"), ["TZ=UTC"])
        self.assertEqual(values("browserd", "Secret"), [
            "assistants-browser-token,type=env,target=ASSISTANTS_BROWSER_TOKEN"])
        self.assertEqual(values("browserd", "ReadOnly"), ["true"])
        self.assertEqual(values("browserd", "SeccompProfile"),
                         ["/etc/assistants/assistants-browser.json"])

    def test_shared_volumes(self):
        for name in ("agent", "server"):
            self.assertEqual(values(name, "Pod"), ["assistants.pod"])
            for vol, path in (("home", "/home/agent"), ("config", "/config"),
                              ("temp", "/run/assistants-temp")):
                readonly = (vol == "config") == (name == "agent")
                mode = "ro,z" if readonly else "z"
                self.assertIn(f"assistants-{vol}.volume:{path}:{mode}", values(name, "Volume"))
        self.assertEqual(values("browserd", "Pod"), ["assistants-browser.pod"])
        self.assertIn("Type=tmpfs", (ROOT / "assistants-temp.volume").read_text())

    def test_manual_start(self):
        for path in ROOT.iterdir():
            for line in path.read_text().splitlines():
                self.assertFalse(line.startswith("WantedBy="))
                if line.startswith("PublishPort="):
                    self.assertTrue(line.startswith("PublishPort=127.0.0.1:"))

    def test_generate(self):
        generator = Path("/usr/libexec/podman/quadlet")
        if not generator.exists():
            self.skipTest("Quadlet is not installed")
        result = subprocess.run([generator, "-dryrun"], capture_output=True, text=True,
                                env=dict(os.environ, QUADLET_UNIT_DIRS=str(ROOT)))
        self.assertEqual(result.returncode, 0, result.stderr)
        for unit in ROOT.glob("*.container"):
            self.assertIn(unit.stem + ".service", result.stdout)
