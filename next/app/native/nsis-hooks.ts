export function uninstallerCopyHooks(hooks: string, copyTo: string): string {
  for (const path of [hooks, copyTo]) {
    if (/["$\r\n]/.test(path)) throw new Error(`${path} cannot be written into an NSIS script`);
  }
  return `!define PLUXY_UNINSTALLER_COPY "${copyTo}"\n!include "${hooks}"\n`;
}
