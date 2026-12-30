"""Check the live image's asset stage with a tiny, synthetic build context."""
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest


ISOLATED = Path(__file__).resolve().parents[1]
GROUPS = ("fixtures", "challenge", "selfreview", "constraints", "continuity", "ledger")


class TestAssets(unittest.TestCase):
    def test_private_build_modes_become_read_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "source"
            root.mkdir()
            shutil.copyfile(ISOLATED.parents[1] / ".dockerignore", root / ".dockerignore")
            shutil.copyfile(ISOLATED / "Dockerfile.live", root / "Dockerfile")
            expected = {"staged/argus": 0o555}
            for group in GROUPS:
                folder = root / "benchmarks" / group / "nested"
                folder.mkdir(parents=True, mode=0o700)
                for name, mode in (("small.txt", 0o600), ("executable.sh", 0o755)):
                    f = folder / name
                    f.write_text(group)
                    f.chmod(mode)
                    expected[f"staged/argus/{group}/nested/{name}"] = 0o444
                (folder / "ignored.log").write_text("omitted")
                expected[f"staged/argus/{group}"] = 0o555
                expected[f"staged/argus/{group}/nested"] = 0o555

            output = Path(tmp) / "stage.tar"
            subprocess.run(["docker", "build", "--network=none", "--target", "assets",
                            "--output", f"type=tar,dest={output}", str(root)], check=True)
            with tarfile.open(output) as image:
                installed = {entry.name: entry.mode for entry in image if entry.name.startswith("staged/")}
                self.assertEqual(installed, expected)
                for group in GROUPS:
                    data = image.extractfile(f"staged/argus/{group}/nested/small.txt")
                    self.assertEqual(data.read(), group.encode())


if __name__ == "__main__":
    unittest.main()
