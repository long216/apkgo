Unicode true
!include "wails_tools.nsh"
!include "MUI.nsh"
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIAddVersionKey "ProductName" "${INFO_PRODUCTNAME}"
VIAddVersionKey "FileDescription" "shengshu 应用发布工作台"
!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"
Name "${INFO_PRODUCTNAME}"
OutFile "..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe"
InstallDir "$PROGRAMFILES64\shengshu"
ShowInstDetails show
Function .onInit
 !insertmacro wails.checkArchitecture
FunctionEnd
Section
 !insertmacro wails.setShellContext
 !insertmacro wails.webview2runtime
 SetOutPath $INSTDIR
 !insertmacro wails.files
 CreateShortcut "$SMPROGRAMS\shengshu.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
 !insertmacro wails.writeUninstaller
SectionEnd
Section "uninstall"
 !insertmacro wails.setShellContext
 Delete "$SMPROGRAMS\shengshu.lnk"
 RMDir /r "$INSTDIR"
 !insertmacro wails.deleteUninstaller
 ; Keep the user's SQLite profiles, credentials and history.
SectionEnd
