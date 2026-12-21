package viewer

import (
	"strings"
	"text/template"
)

// Only static, trusted fragments enter this template. Names, paths and
// credentials remain runtime data handled by the file manager itself.
func renderFileManager(en bool) string {
	labels := map[string][2]string{
		"language":                     {"zh-CN", "en-US"},
		"deleteFolderWarning":          {"确定要永久删除 “${entry.name}” 和其中的所有内容吗？此操作无法撤销。", "Permanently delete “${entry.name}” and all its contents? This cannot be undone."},
		"deleteFileWarning":            {"确定要永久删除 “${entry.name}” 吗？此操作无法撤销。", "Permanently delete “${entry.name}”? This cannot be undone."},
		"xdeskFileTransfer":            {"XDesk 文件传输", "XDesk File Transfer"},
		"remoteDevice":                 {"远端设备", "Remote device"},
		"selectOrDragFilesEither":      {"勾选或拖拽即可双向传输（自动打包 ZIP · 断点续传）", "Select or drag files either way · ZIP folders · Resume transfers"},
		"minimize":                     {"最小化", "Minimize"},
		"maximizeOrRestore":            {"最大化或还原", "Maximize or restore"},
		"maximizeRestore":              {"最大化 / 还原", "Maximize / restore"},
		"closeWindow":                  {"关闭窗口", "Close window"},
		"close":                        {"关闭", "Close"},
		"thisComputer":                 {"本机电脑", "This computer"},
		"local":                        {"本地", "Local"},
		"up":                           {"上一级", "Up"},
		"newFolder":                    {"新建文件夹", "New folder"},
		"new":                          {"新建", "New"},
		"refresh":                      {"刷新", "Refresh"},
		"selectAll":                    {"全选文件", "Select all"},
		"name":                         {"名称", "Name"},
		"size":                         {"大小", "Size"},
		"items0":                       {"0 项", "Items: 0"},
		"noneSelected":                 {"未选择", "None selected"},
		"upload":                       {"上传", "Upload"},
		"download":                     {"下载", "Download"},
		"doubleClickToOpen":            {"双击文件夹进入", "Double-click to open"},
		"dragToTransfer":               {"拖拽行可互传", "Drag to transfer"},
		"remote":                       {"远端", "Remote"},
		"home":                         {"主目录", "Home"},
		"drivesRoot":                   {"盘符 / 根", "Drives / root"},
		"newRemoteFolder":              {"远端新建文件夹", "New remote folder"},
		"transfers0":                   {"传输队列 (0)", "Transfers (0)"},
		"clearFinished":                {"清空已完成", "Clear finished"},
		"noTransfers":                  {"暂无传输任务", "No transfers"},
		"enterFolderName":              {"请输入文件夹名称", "Enter folder name"},
		"cancel":                       {"取消", "Cancel"},
		"create":                       {"创建", "Create"},
		"rename":                       {"重命名", "Rename"},
		"enterNewName":                 {"请输入新名称", "Enter new name"},
		"save":                         {"保存", "Save"},
		"confirmDeletion":              {"确认删除", "Confirm deletion"},
		"deletePermanently":            {"永久删除", "Delete permanently"},
		"xdeskFileTransferLabel":       {"XDesk 文件传输 — ${DEVICE}", "XDesk File Transfer — ${DEVICE}"},
		"loadingDirectory":             {"正在读取目录…", "Loading directory…"},
		"emptyDirectory":               {"目录为空", "Empty directory"},
		"renameLabel":                  {"改名", "Rename"},
		"delete":                       {"删除", "Delete"},
		"folder":                       {"文件夹", "Folder"},
		"items":                        {"${st.entries.length} 项", "Items: ${st.entries.length}"},
		"selectedFoldersToZip":         {"已选 ${st.selected.size} 项（含 ${selDirs} 个文件夹将自动打包 ZIP）", "Selected: ${st.selected.size} (folders to zip: ${selDirs})"},
		"filesSelected":                {"已选 ${st.selected.size} 个文件 (${fmtBytes(selBytes)})", "Files selected: ${st.selected.size} (${fmtBytes(selBytes)})"},
		"loadFailed":                   {"加载失败: ", "Load failed: "},
		"openARemoteFolderOn":          {"请先在右侧进入具体的远端文件夹", "Open a remote folder on the right first"},
		"uploadsQueued":                {"已加入上传队列 (${res.queued} 个文件)", "Uploads queued: ${res.queued}"},
		"uploadRequestFailed":          {"上传请求失败: ", "Upload request failed: "},
		"openALocalFolderOn":           {"请先在左侧进入具体的本机文件夹", "Open a local folder on the left first"},
		"downloadsQueued":              {"已加入下载队列 (${res.queued} 个文件)", "Downloads queued: ${res.queued}"},
		"downloadRequestFailed":        {"下载请求失败: ", "Download request failed: "},
		"openADirectoryBeforeCreating": {"请先进入具体目录后再新建文件夹", "Open a directory before creating a folder"},
		"newLocalFolder":               {"在本机新建文件夹", "New local folder"},
		"newRemoteFolderLabel":         {"在远端新建文件夹", "New remote folder"},
		"folderCreated":                {"文件夹已创建", "Folder created"},
		"creationFailed":               {"创建失败: ", "Creation failed: "},
		"unknownError":                 {"未知错误", "Unknown error"},
		"renameLocalFolder":            {"重命名本机文件夹", "Rename local folder"},
		"renameLocalFile":              {"重命名本机文件", "Rename local file"},
		"renameRemoteFolder":           {"重命名远端文件夹", "Rename remote folder"},
		"renameRemoteFile":             {"重命名远端文件", "Rename remote file"},
		"renamed":                      {"已重命名", "Renamed"},
		"renameFailed":                 {"重命名失败: ", "Rename failed: "},
		"deleteLocalFolder":            {"删除本机文件夹", "Delete local folder"},
		"deleteLocalFile":              {"删除本机文件", "Delete local file"},
		"deleteRemoteFolder":           {"删除远端文件夹", "Delete remote folder"},
		"deleteRemoteFile":             {"删除远端文件", "Delete remote file"},
		"deleted":                      {"已删除", "Deleted"},
		"deleteFailed":                 {"删除失败: ", "Delete failed: "},
		"transfersActive":              {"传输队列 (${tasks.length} · ${active} 进行中)", "Transfers (${tasks.length} · ${active} active)"},
		"transfers":                    {"传输队列 (${tasks.length})", "Transfers (${tasks.length})"},
		"showInFolder":                 {"打开位置", "Show in folder"},
		"done":                         {"已完成", "Done"},
		"failed":                       {"失败", "Failed"},
		"cancelled":                    {"已取消", "Cancelled"},
		"openARemoteFolderOnLabel":     {"请先在右侧进入具体的远端文件夹后再拖入文件", "Open a remote folder on the right before dropping files"},
		"uploadFailed":                 {"拖入上传失败 (${file.name}): ", "Upload failed (${file.name}): "},
		"droppedFilesQueued":           {"已将 ${queued} 个拖入文件加入上传队列", "Dropped files queued: ${queued}"},
	}
	lang := 0
	if en {
		lang = 1
	}
	values := make(map[string]string, len(labels))
	for k, pair := range labels {
		values[k] = pair[lang]
	}
	t := template.Must(template.New("filemanager").Option("missingkey=error").Parse(fileManagerTemplate))
	var out strings.Builder
	if err := t.Execute(&out, values); err != nil {
		panic(err)
	}
	return out.String()
}
