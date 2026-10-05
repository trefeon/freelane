import { test, expect } from "@playwright/test";
import { loadFixtures, mockDashboard, mockSettingsOverlay } from "./mocks.js";
import { adminUrl } from "./mock-data.js";

// Dashboard local-time coverage: account clocks remain in each account's
// upstream reset zone while browser-local conversions follow the viewer zone.
// The countdown remains anchored to the same absolute wire instant.
test.describe("dashboard local time (mock backend)", () => {
  test("per-account reset zones and browser-local clocks stay distinct", async ({
    browser,
  }) => {
    const jakarta = await renderedAccountsInZone(
      browser,
      "Asia/Jakarta",
      "id-ID",
    );
    const york = await renderedAccountsInZone(
      browser,
      "America/New_York",
      "en-US",
    );

    for (const view of [jakarta, york]) {
      expect(view.accountTexts).toHaveLength(5);
      expect(view.accountTexts[0]).toContain("Oct 2, 12:00 AM");
      expect(view.accountTexts[0]).toContain("America/Los_Angeles");
      expect(view.accountTexts[1]).toContain("Oct 2, 04:00 PM");
      expect(view.accountTexts[1]).toContain("Asia/Tokyo");
      expect(view.accountTexts[2]).toContain(
        `Browser-local reset time: Oct 2, ${view === jakarta ? "02:00 PM" : "03:00 AM"}`,
      );
      expect(view.accountTexts[2]).not.toContain("Browser locale region");
      expect(view.accountTexts[2]).not.toContain("America/");
      expect(view.accountTexts[2]).not.toContain("Asia/");
      expect(view.accountTexts[3]).toContain("15:04 Jan 2");
      expect(view.accountTexts[3]).toContain("Europe/London");
      expect(view.accountTexts[4]).toContain(
        "Reset time (source timezone not reported): 15:04 Jan 2",
      );
      expect(view.accountTexts[4]).not.toContain("browser time");
      expect(view.accountTexts[4]).not.toContain("Browser-local reset time");
      expect(view.accountTexts[3]).not.toContain("browser time");
      expect(
        view.accountTexts[2].match(/Oct 2, (?:02:00 PM|03:00 AM)/g) ?? [],
      ).toHaveLength(1);
      expect(view.stripText).toContain("Account #1 resets in 19h 0m");
      expect(view.stripText).not.toContain("shared for all accounts");
    }

    expect(jakarta.accountTexts[0]).toContain(
      "browser time (Asia/Jakarta): Oct 2, 02:00 PM",
    );
    expect(jakarta.accountTexts[1]).toContain(
      "browser time (Asia/Jakarta): Oct 2, 02:00 PM",
    );
    expect(york.accountTexts[0]).toContain(
      "browser time (America/New_York): Oct 2, 03:00 AM",
    );
    expect(york.accountTexts[1]).toContain(
      "browser time (America/New_York): Oct 2, 03:00 AM",
    );

    // Locale region is display metadata, never substituted for the upstream
    // country reported on either account row.
    expect(jakarta.probeText).toContain("Browser locale region: ID");
    expect(jakarta.probeText).toContain("browser timezone: Asia/Jakarta");
    expect(york.probeText).toContain("Browser locale region: US");
    expect(york.probeText).toContain("browser timezone: America/New_York");
    for (const view of [jakarta, york]) {
      expect(view.countryTexts[0]).toContain(
        "Last upstream-reported country: US",
      );
      expect(view.countryTexts[1]).toContain(
        "Last upstream-reported country: JP",
      );
      expect(view.countryTexts[2]).toContain(
        "Last upstream-reported country: not reported",
      );
      expect(view.countryTexts[3]).toContain(
        "Last upstream-reported country: GB",
      );
      expect(view.countryTexts[4]).toContain(
        "Last upstream-reported country: AU",
      );
      expect(view.countryTexts[5]).toContain(
        "Last upstream-reported country: CA",
      );
      expect(view.countryTexts[6]).toContain(
        "Last upstream-reported country: NZ",
      );
    }
  });
});
