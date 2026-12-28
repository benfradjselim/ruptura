#!/usr/bin/env python3
"""Tests of the Job that creates the API key: scripts/test_api_key_job.py

Renders the chart with helm, then runs the script of the Job with a curl that
answers what each test asks for.
"""

import json
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

import yaml

CHART = pathlib.Path(__file__).resolve().parent.parent / "helm"
ACCOUNT = "/var/run/secrets/kubernetes.io/serviceaccount"
SECRET = "ruptura-secret"
CURL = """#!/bin/bash
printf '%s\\n' "$*" >> "$STUB/calls"
case " $* " in
  *" -d @- "*) cat > "$STUB/body"; printf '%s' "$POST" ;;
  *) printf '%s' "$GET" ;;
esac
"""


def render(chart=CHART, release="ruptura"):
    out = subprocess.run(["helm", "template", release, str(chart), "-n", "ruptura-system"],
                         check=True, capture_output=True, text=True).stdout
    return {(d["kind"], d["metadata"]["name"]): d for d in yaml.safe_load_all(out) if d}


def key_job(objects):
    [job] = [d for (kind, _), d in objects.items() if kind == "Job"]
    return job


class ApiKeyJob(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        objects = render()
        cls.role = objects["Role", "ruptura-init-apikey"]
        pod = key_job(objects)["spec"]["template"]["spec"]
        cls.script = pod["containers"][0]["command"][-1]

    def run_job(self, get, post="201"):
        with tempfile.TemporaryDirectory() as tmp:
            stub = pathlib.Path(tmp)
            (stub / "curl").write_text(CURL)
            (stub / "curl").chmod(0o755)
            (stub / "token").write_text("token")
            env = {**os.environ, "PATH": f"{tmp}:{os.environ['PATH']}", "STUB": tmp, "GET": get, "POST": post,
                   "SECRET_NAME": SECRET, "NAMESPACE": "ruptura-system"}
            done = subprocess.run(["bash", "-c", self.script.replace(ACCOUNT, tmp)],
                                  env=env, capture_output=True, text=True)
            body = stub / "body"
            return {
                "code": done.returncode,
                "output": done.stdout + done.stderr,
                "calls": (stub / "calls").read_text().replace(tmp, ACCOUNT).splitlines(),
                "sent": json.loads(body.read_text()) if body.exists() else None,
            }

    def test_a_changed_job_has_another_name(self):
        """Kubernetes refuses a change to the pod template of an existing Job."""
        name = key_job(render())["metadata"]["name"]
        self.assertNotEqual(name, "ruptura-init-apikey", "the name of the Job of 8.10.0, which has another template")
        self.assertEqual(name, key_job(render())["metadata"]["name"])
        with tempfile.TemporaryDirectory() as tmp:
            changed = pathlib.Path(tmp) / "helm"
            shutil.copytree(CHART, changed)
            template = changed / "templates" / "job-init-apikey.yaml"
            template.write_text(template.read_text().replace("ubi-minimal:latest", "ubi-minimal:9.9"))
            self.assertNotEqual(name, key_job(render(changed))["metadata"]["name"])

    def test_the_name_of_the_job_fits_a_label(self):
        name = key_job(render(release="r" * 53))["metadata"]["name"]
        self.assertRegex(name, r"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")

    def test_reads_only_its_own_secret(self):
        for rule in self.role["rules"]:
            self.assertEqual((rule["apiGroups"], rule["resources"]), ([""], ["secrets"]))
        by_verb = {tuple(r["verbs"]): r.get("resourceNames") for r in self.role["rules"]}
        # Kubernetes cannot limit "create" to a name.
        self.assertEqual(by_verb, {("get",): [SECRET], ("create",): None})

    def test_verifies_the_certificate_of_the_api(self):
        calls = self.run_job(get="404")["calls"]
        self.assertEqual(len(calls), 2)
        for call in calls:
            self.assertIn(f"--cacert {ACCOUNT}/ca.crt", call)
            self.assertIn("https://kubernetes.default.svc/", call)
            self.assertNotRegex(call, r"(^| )(-k|--insecure)( |$)")

    def test_never_shows_the_key(self):
        for post, code in (("201", 0), ("403", 1)):
            with self.subTest(post=post):
                run = self.run_job(get="404", post=post)
                key = run["sent"]["stringData"]["api-key"]
                self.assertRegex(key, r"^[0-9a-f]{64}$")
                self.assertEqual(run["code"], code)
                self.assertNotIn(key, run["output"])
                self.assertNotIn(key, "\n".join(run["calls"]))

    def test_never_replaces_a_key(self):
        kept = self.run_job(get="200")
        self.assertEqual((kept["code"], kept["sent"], len(kept["calls"])), (0, None, 1))
        # Unreadable, or created by someone else in between: stop there.
        self.assertIsNone(self.run_job(get="403")["sent"])
        self.assertEqual(self.run_job(get="403")["code"], 1)
        self.assertEqual(self.run_job(get="404", post="409")["code"], 1)
        self.assertNotRegex(self.script, r"-X|--request|PUT|PATCH|DELETE")


if __name__ == "__main__":
    unittest.main()
