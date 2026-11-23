//go:build windows

package sandbox

// appcontainer_acl_windows.go —— AppContainer 的 **Win32 ACL/profile 水管件**
// （2026-11-21 从 appcontainer_windows.go 拆出：文件预算 BM001「要长大先拆」）。
// 职责只有两件：AppContainer profile 的建/删、工作区 DACL 的授予/恢复（SDDL
// 圆环转换 + ACE 插入点判据）。provider 装配（属性链/启动/生命周期）在
// appcontainer_windows.go——两边是"水管件"与"装配体"的关系，不是两份实现。

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 惰性绑定（x/sys 未提供 AppContainer 全套 API）。
var (
	moduserenv                    = windows.NewLazySystemDLL("userenv.dll")
	procCreateAppContainerProfile = moduserenv.NewProc("CreateAppContainerProfile")
	procDeleteAppContainerProfile = moduserenv.NewProc("DeleteAppContainerProfile")

	modadvapi32acl            = windows.NewLazySystemDLL("advapi32.dll")
	procGetNamedSecurityInfoW = modadvapi32acl.NewProc("GetNamedSecurityInfoW")
	procSetNamedSecurityInfoW = modadvapi32acl.NewProc("SetNamedSecurityInfoW")
	procConvertSDToStringSDW  = modadvapi32acl.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")
	procConvertStringSDToSDW  = modadvapi32acl.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
)

// Win32 常量（ACL 侧；SDK 同值）。
const (
	seFileObject            = 1 // SE_FILE_OBJECT
	daclSecurityInformation = 0x00000004
	// ACE：AppContainer SID 的 File All（Generic All 0x1F01FF = 文件全部权限），
	// OICI（对象继承+容器继承）让工作区新文件自动带 ACE。
	appContainerWorkspaceACE = "(A;OICI;0x1F01FF;;;%s)"
)

// createAppContainerProfile 建一个**无 capability** 的 AppContainer profile
// （无 internet capability ⇒ 子进程网络全断）。返回容器 SID（ACE 授予面）。
func createAppContainerProfile(name string) (*windows.SID, error) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("sandbox appcontainer: 容器名编码失败: %w", err)
	}
	display, _ := windows.UTF16PtrFromString("Seelex sandbox " + name)
	description, _ := windows.UTF16PtrFromString("Seelex per-execution AppContainer")
	var sid *windows.SID
	hr, _, callErr := procCreateAppContainerProfile.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(display)),
		uintptr(unsafe.Pointer(description)),
		0, 0, // 无 capability = 网络全断
		uintptr(unsafe.Pointer(&sid)),
	)
	if hr != 0 { // HRESULT 非 0 = 失败（S_OK==0）
		return nil, fmt.Errorf("sandbox appcontainer: CreateAppContainerProfile: hr=0x%x %v", hr, callErr)
	}
	if sid == nil {
		return nil, fmt.Errorf("sandbox appcontainer: CreateAppContainerProfile 返回空 SID")
	}
	return sid, nil
}

// deleteAppContainerProfile 删除 profile（收尾必做；删除失败只浪费一个 profile
// 目录，不影响安全语义——SID 已不在任何 ACL 里）。
func deleteAppContainerProfile(name string) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	hr, _, _ := procDeleteAppContainerProfile.Call(uintptr(unsafe.Pointer(namePtr)))
	_ = hr
}

// grantWorkspaceACE 给工作区根追加一条 AppContainer SID 的 File All ACE
// （OICI 继承到子树），返回原 DACL 的 SDDL 供收尾恢复。
//
// SDDL 形态："O:… G:… D:flags(ace)(ace)… S:…"——flags（如 AI）紧跟 D:，**插入点在
// DACL 段的第一个 "(" 之前**（ACE 序列头部 = 优先求值），避开 flags。
func grantWorkspaceACE(root string, sid *windows.SID) (string, error) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return "", fmt.Errorf("sandbox appcontainer: 工作区路径编码失败: %w", err)
	}
	var sd uintptr
	var daclPtr uintptr
	hr, _, callErr := procGetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(rootPtr)), uintptr(seFileObject), uintptr(daclSecurityInformation),
		0, 0, uintptr(unsafe.Pointer(&daclPtr)), 0, uintptr(unsafe.Pointer(&sd)),
	)
	if hr != 0 {
		return "", fmt.Errorf("sandbox appcontainer: GetNamedSecurityInfo: hr=0x%x %v", hr, callErr)
	}
	defer windows.LocalFree(windows.Handle(sd))

	var sddlPtr *uint16
	var sddlLen uint32
	if ok, _, callErr := procConvertSDToStringSDW.Call(
		sd, 1 /* SDDL_REVISION_1 */, uintptr(daclSecurityInformation),
		uintptr(unsafe.Pointer(&sddlPtr)), uintptr(unsafe.Pointer(&sddlLen)),
	); ok == 0 {
		return "", fmt.Errorf("sandbox appcontainer: SD→SDDL: %v", callErr)
	}
	prevSDDL := windows.UTF16ToString(unsafe.Slice(sddlPtr, sddlLen))
	windows.LocalFree(windows.Handle(unsafe.Pointer(sddlPtr)))

	ace := fmt.Sprintf(appContainerWorkspaceACE, sid.String())
	newSDDL, ok := insertSDDLACE(prevSDDL, ace)
	if !ok {
		return "", fmt.Errorf("sandbox appcontainer: SDDL 无 DACL 段（%q）", prevSDDL)
	}

	newSD, err := sddlToSecurityDescriptor(newSDDL)
	if err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(newSD))

	hr, _, callErr = procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(rootPtr)), uintptr(seFileObject), uintptr(daclSecurityInformation),
		0, 0, uintptr(unsafe.Pointer(&newSD)), 0,
	)
	if hr != 0 {
		return "", fmt.Errorf("sandbox appcontainer: SetNamedSecurityInfo: hr=0x%x %v", hr, callErr)
	}
	return prevSDDL, nil
}

// revertWorkspaceACE 把工作区根的 DACL 恢复为授予前的 SDDL（Close 必做）。
// 尽力而为：恢复失败只留一条孤儿 ACE（容器已删，SID 不再被任何进程持有）。
func revertWorkspaceACE(root, prevSDDL string) {
	if prevSDDL == "" {
		return
	}
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return
	}
	newSD, sdErr := sddlToSecurityDescriptor(prevSDDL)
	if sdErr != nil {
		return
	}
	defer windows.LocalFree(windows.Handle(newSD))
	hr, _, _ := procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(rootPtr)), uintptr(seFileObject), uintptr(daclSecurityInformation),
		0, 0, uintptr(unsafe.Pointer(&newSD)), 0,
	)
	_ = hr
}

// insertSDDLACE 把一条 ACE 插进 SDDL 的 DACL 段头部（D:flags 之后、第一个 ACE 之前）。
func insertSDDLACE(sddl, ace string) (string, bool) {
	daclIndex := strings.Index(sddl, "D:")
	if daclIndex < 0 {
		return "", false
	}
	rest := sddl[daclIndex+2:]
	if open := strings.Index(rest, "("); open >= 0 {
		return sddl[:daclIndex+2+open] + ace + sddl[daclIndex+2+open:], true
	}
	// DACL 段无 ACE（"D:" 直接接下一段）：ACE 紧跟 flags 插入。
	return sddl[:daclIndex+2] + ace + sddl[daclIndex+2:], true
}

// sddlToSecurityDescriptor 把 SDDL 字符串转回 SD（SetNamedSecurityInfo 的入参）。
func sddlToSecurityDescriptor(sddl string) (uintptr, error) {
	sddlPtr, err := windows.UTF16PtrFromString(sddl)
	if err != nil {
		return 0, fmt.Errorf("sandbox appcontainer: SDDL 编码失败: %w", err)
	}
	var sd uintptr
	var sdLen uint32
	if ok, _, callErr := procConvertStringSDToSDW.Call(
		uintptr(unsafe.Pointer(sddlPtr)), 1, uintptr(daclSecurityInformation),
		uintptr(unsafe.Pointer(&sd)), uintptr(unsafe.Pointer(&sdLen)),
	); ok == 0 {
		return 0, fmt.Errorf("sandbox appcontainer: SDDL→SD: %v", callErr)
	}
	return sd, nil
}
