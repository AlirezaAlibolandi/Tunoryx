import json
import os
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

root = Path(__file__).resolve().parents[1] / "cmd" / "tunoryx" / "web"
settings = {
    "Enabled": True,
    "Strict": True,
    "Families": ["openai", "youtube"],
    "IntervalMinutes": 60,
    "RetryMinutes": 10,
    "TimeoutSeconds": 10,
}
services = [
    {"Family": "openai", "URL": "https://api.openai.com/v1/models", "Enabled": True, "Ready": 1, "Failed": 0, "Pending": 0, "Checking": 0},
    {"Family": "youtube", "URL": "https://www.youtube.com/generate_204", "Enabled": True, "Ready": 0, "Failed": 1, "Pending": 0, "Checking": 0},
]
row = {"ID": "abcd1234ef567890", "Protocol": "vless", "IP": "8.8.8.8", "Status": "Ready", "LatencyMS": 130, "HTTPStatus": 401, "CheckedAt": "2026-12-17T06:00:00Z", "Reason": ""}
writes = []


def handle(route):
    """Serve the dashboard and controlled service API responses."""
    request = route.request
    path = urlsplit(request.url).path
    if request.method in ("PUT", "POST", "PATCH"):
        writes.append((request.method, request.url, request.post_data))
        route.fulfill(status=204 if request.method != "POST" else 202)
        return
    if path == "/admin":
        route.fulfill(path=str(root / "index.html"), content_type="text/html")
    elif path.startswith("/assets/"):
        route.fulfill(path=str(root / path.rsplit("/", 1)[-1]))
    elif path == "/api/service-pools":
        route.fulfill(json={"settings": settings, "services": services})
    elif path.startswith("/api/service-pools/"):
        route.fulfill(json={"items": [row], "total": 1, "offset": 0, "limit": 50})
    elif path == "/api/settings/routing":
        route.fulfill(json={"mode": "balanced"})
    elif path == "/api/settings/proxy":
        route.fulfill(json={"enabled": False, "host": "127.0.0.1", "port": 7890})
    elif path == "/api/status":
        route.fulfill(json={})
    elif "events" in path or "stream" in path:
        route.fulfill(content_type="text/event-stream", body="")
    else:
        route.fulfill(json={})


with sync_playwright() as playwright:
    browser = playwright.chromium.launch(executable_path=os.environ.get("CHROMIUM_PATH") or None, headless=True, args=["--no-sandbox"])
    page = browser.new_page(viewport={"width": 1440, "height": 1000})
    page.set_default_timeout(7000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.route("**/*", handle)
    page.goto("http://tunoryx.test/admin")
    page.locator('button[data-page="service-pools"]').click()
    page.get_by_role("heading", name="Service configurations").wait_for()
    assert page.get_by_text("https://api.openai.com/v1/models", exact=True).is_visible()
    assert page.get_by_text("130 ms", exact=True).is_visible()
    page.get_by_role("button", name="Retest", exact=True).click()
    page.get_by_text("Service retest queued.", exact=True).wait_for()
    assert any(method == "POST" and "/openai/retest?id=abcd1234ef567890" in target for method, target, _ in writes)
    page.get_by_role("combobox", name="Service", exact=True).select_option("youtube")
    page.get_by_text("https://www.youtube.com/generate_204", exact=True).wait_for()
    page.get_by_text("Service pool settings", exact=True).click()
    page.get_by_role("checkbox", name="Require ready configurations", exact=True).uncheck()
    page.get_by_role("button", name="Save settings", exact=True).click()
    page.wait_for_function("document.querySelector('#notice').textContent.includes('Settings saved')")
    assert any(method == "PUT" and not json.loads(body)["Strict"] for method, _, body in writes)
    page.locator("[data-language-picker]").select_option("fa")
    page.get_by_role("heading", name="کانفیگ‌های سرویس").wait_for()
    page.set_viewport_size({"width": 390, "height": 844})
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    assert not errors, errors
    browser.close()
    print("Service pools browser fixture PASS")
