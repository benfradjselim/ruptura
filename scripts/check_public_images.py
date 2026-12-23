#!/usr/bin/env python3
"""Checks that every image named in the manifests, the chart, the bundle, the
Dockerfiles and the docs can be pulled without an account.

    scripts/check_public_images.py             images of a coming release may be missing
    scripts/check_public_images.py --release   every image must be there
"""
import json
import re
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SOURCES = ["README.md", "bundle", "catalog", "catalog.Dockerfile", "docker-compose.yml", "helm", "install", "site/docs", "workdir"]
OWN = ("docker.io/selimbf/", "ghcr.io/benfradjselim/")
HOSTS = r"docker\.io|ghcr\.io|quay\.io|gcr\.io|registry\.k8s\.io|registry\.(?:access\.)?redhat\.(?:com|io)"
FULL_NAME = re.compile(rf"(?<![\w./-])((?:{HOSTS})/[a-z0-9][\w./-]*[a-z0-9](?::[\w][\w.-]*\w|@sha256:[0-9a-f]{{64}}))")
FROM = re.compile(r"^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?", re.IGNORECASE | re.MULTILINE)
MANIFEST_TYPES = ", ".join([
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
])
TIMEOUT_SECONDS = 30


def full_name(image):
    """Adds the registry and the tag Docker assumes."""
    first = image.split("/")[0]
    if "/" not in image:
        image = f"docker.io/library/{image}"
    elif "." not in first and ":" not in first:
        image = f"docker.io/{image}"
    return image if "@" in image or ":" in image.rsplit("/", 1)[1] else f"{image}:latest"


def images_in(name, text):
    found = set(FULL_NAME.findall(text))
    if name.endswith("Dockerfile"):
        lines = FROM.findall(text)
        stages = {stage for _, stage in lines if stage}
        found |= {full_name(image) for image, _ in lines if image not in stages and image != "scratch" and "$" not in image}
    return found


def tracked_files():
    listed = subprocess.run(["git", "ls-files", "--", *SOURCES], cwd=ROOT, check=True, capture_output=True, text=True)
    return [name for name in listed.stdout.splitlines() if not re.search(r"_test\.go$|(^|/)CHANGELOG|/blog/|package-lock", name)]


def all_images():
    images = {}
    for name in tracked_files():
        text = (ROOT / name).read_text(encoding="utf-8", errors="ignore")
        for image in images_in(name, text):
            images = {**images, image: [*images.get(image, []), name]}
    return images


def request(url, headers, method="HEAD"):
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers, method=method), timeout=TIMEOUT_SECONDS) as answer:
            return answer.status, answer.headers, answer.read()
    except urllib.error.HTTPError as error:
        return error.code, error.headers, b""


def anonymous_status(image):
    """Asks for the manifest as docker pull does without a login."""
    host, rest = image.split("/", 1)
    repository, reference = rest.split("@") if "@" in rest else rest.rsplit(":", 1)
    url = f"https://{'registry-1.docker.io' if host == 'docker.io' else host}/v2/{repository}/manifests/{reference}"
    accept = {"Accept": MANIFEST_TYPES}
    status, headers, _ = request(url, accept)
    if status != 401:
        return status
    challenge = dict(re.findall(r'(\w+)="([^"]*)"', headers.get("WWW-Authenticate", "")))
    if "realm" not in challenge:
        return status
    query = urllib.parse.urlencode({"service": challenge.get("service", ""), "scope": f"repository:{repository}:pull"})
    token_status, _, body = request(f"{challenge['realm']}?{query}", {}, "GET")
    if token_status != 200:
        return token_status
    answer = json.loads(body)
    return request(url, {**accept, "Authorization": f"Bearer {answer.get('token') or answer.get('access_token')}"})[0]


def coming_versions():
    """Versions of this checkout: their images are published after the merge."""
    chart = (ROOT / "helm/Chart.yaml").read_text(encoding="utf-8")
    return re.findall(r'^(?:version|appVersion): "?([\d.]+)', chart, re.MULTILINE)


def is_coming(image, versions):
    return image.startswith(OWN) and any(re.search(rf"v?{re.escape(version)}$", image) for version in versions)


def main():
    release = "--release" in sys.argv[1:]
    versions = coming_versions()
    failed = 0
    for image, files in sorted(all_images().items()):
        status = anonymous_status(image)
        if status == 404 and not release and is_coming(image, versions):
            print(f"coming {image}")
            continue
        print(f"{status}    {image}")
        if status != 200:
            failed += 1
            print(f"::error::{image} cannot be pulled without an account (HTTP {status}): {', '.join(files)}")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
