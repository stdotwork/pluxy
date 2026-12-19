import { describe, expect, test } from "bun:test";
import { uninstallerCopyHooks } from "../native/nsis-hooks";

describe("uninstallerCopyHooks", () => {
  test("defines where the uninstaller is copied, then includes the real hooks", () => {
    expect(uninstallerCopyHooks("C:\\src\\nsis\\hooks.nsh", "C:\\work\\uninstall-0.2.0.exe")).toBe(
      '!define PLUXY_UNINSTALLER_COPY "C:\\work\\uninstall-0.2.0.exe"\n!include "C:\\src\\nsis\\hooks.nsh"\n',
    );
  });

  test("refuses a path NSIS would read as something else", () => {
    for (const bad of ['C:\\a"b', "C:\\$INSTDIR", "C:\\a\nb"]) {
      expect(() => uninstallerCopyHooks("C:\\hooks.nsh", bad)).toThrow("cannot be written");
      expect(() => uninstallerCopyHooks(bad, "C:\\u.exe")).toThrow("cannot be written");
    }
  });
});
