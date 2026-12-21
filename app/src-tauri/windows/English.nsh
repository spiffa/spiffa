; The installer's words, in place of Tauri's own (tauri-bundler's
; nsis/languages/English.nsh, which has every name here), and what it does as its
; window opens. Tauri's template includes this file once its variables are there,
; which hooks.nsh comes before.

LangString addOrReinstall ${LANG_ENGLISH} "Install ${PRODUCTNAME} ${VERSION} again"
LangString alreadyInstalled ${LANG_ENGLISH} "Already Installed"
LangString alreadyInstalledLong ${LANG_ENGLISH} "${PRODUCTNAME} ${VERSION} is already installed. Select the operation you want to perform and click Next to continue."
LangString appRunning ${LANG_ENGLISH} "{{product_name}} is open. Close it, then try again."
LangString noPermissionToCloseApp ${LANG_ENGLISH} "This installer may not close {{product_name}}. Close it, then try again."
LangString appRunningOkKill ${LANG_ENGLISH} "{{product_name}} is open.$\nClick OK to close it and go on."
LangString chooseMaintenanceOption ${LANG_ENGLISH} "Choose the maintenance option to perform."
LangString chooseHowToInstall ${LANG_ENGLISH} "Choose how you want to install ${PRODUCTNAME}."
LangString createDesktop ${LANG_ENGLISH} "Create desktop shortcut"
LangString dontUninstall ${LANG_ENGLISH} "Install ${PRODUCTNAME} ${VERSION}"
LangString dontUninstallDowngrade ${LANG_ENGLISH} "Install ${PRODUCTNAME} ${VERSION} (not over a newer version)"
LangString failedToKillApp ${LANG_ENGLISH} "{{product_name}} could not be closed. Close it, then try again."
LangString installingWebview2 ${LANG_ENGLISH} "Installing WebView2..."
LangString newerVersionInstalled ${LANG_ENGLISH} "A newer version of ${PRODUCTNAME} is installed. An older one may not open the reviews that the newer one has changed. If you still want this one, click Next to continue."
LangString older ${LANG_ENGLISH} "older"
LangString olderOrUnknownVersionInstalled ${LANG_ENGLISH} "An $R4 version of ${PRODUCTNAME} is installed. The update keeps your reviews, settings, agents and remote access. Click Next to continue."
LangString silentDowngrades ${LANG_ENGLISH} "A newer version is installed, which this installer does not replace silently. Run it with its window.$\n"
LangString unableToUninstall ${LANG_ENGLISH} "Unable to uninstall!"
LangString uninstallApp ${LANG_ENGLISH} "Uninstall ${PRODUCTNAME}"
LangString uninstallBeforeInstalling ${LANG_ENGLISH} "Install ${PRODUCTNAME} ${VERSION}, and remove the files of the other version first"
LangString unknown ${LANG_ENGLISH} "unknown"
LangString webview2AbortError ${LANG_ENGLISH} "Failed to install WebView2! The app can't run without it. Try restarting the installer."
LangString webview2DownloadError ${LANG_ENGLISH} "Error: Downloading WebView2 Failed - $0"
LangString webview2DownloadSuccess ${LANG_ENGLISH} "WebView2 bootstrapper downloaded successfully"
LangString webview2Downloading ${LANG_ENGLISH} "Downloading WebView2 bootstrapper..."
LangString webview2InstallError ${LANG_ENGLISH} "Error: Installing WebView2 failed with exit code $1"
LangString webview2InstallSuccess ${LANG_ENGLISH} "WebView2 installed successfully"
LangString deleteAppData ${LANG_ENGLISH} "Delete the application data"

; Over another version, or with no choice of the user's (/P), this is an update:
; the page about the installed version has installing over it chosen, where the
; template has uninstalling it first, and an uninstaller that it runs all the
; same is told so (UPDATES in hooks.nsh).
Function SpiffaUpdates
  ReadRegStr $0 SHCTX "${UNINSTKEY}" "DisplayVersion"
  ${If} $0 != ""
    ${If} $0 != "${VERSION}"
    ${OrIf} $PassiveMode = 1
      StrCpy $ReinstallPageCheck 2
      System::Call 'kernel32::SetEnvironmentVariable(t "${UPDATES}", t "1")'
    ${EndIf}
  ${EndIf}
FunctionEnd
