import type { PluginCtx } from "../../shell/ctx";

/** Every file selection owns an independent viewer instance and pane. */
export async function openInNewViewer(ctx: PluginCtx, path: string): Promise<void> {
  await ctx.shell.open({
    paneType: "file-viewer",
    params: { path },
    newPane: true,
  });
}
