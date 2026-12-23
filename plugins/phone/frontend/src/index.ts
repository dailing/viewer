import { defineAsyncComponent, reactive } from "vue";
import { definePlugin, type DockInstance, type PluginCtx } from "@viewer/bus-sdk";

interface PhoneDevice {
  device_id: string;
  name: string;
  serial: string;
  managed: boolean;
  online: boolean;
  control_owner: string;
  stream_running: boolean;
}
interface PhoneState { devices: PhoneDevice[] }

function createDockProvider(ctx: PluginCtx) {
  const instances = reactive<DockInstance[]>([]);
  function sync(state: PhoneState): void {
    instances.splice(0, instances.length, ...(state.devices ?? []).filter((device) => device.managed).map((device) => ({
      id: device.device_id,
      label: `${device.name || device.serial} · ${device.device_id}`,
      state: !device.online ? "error" : device.control_owner === "agent" ? "running" : "idle",
      icon: "bi-phone",
    })));
  }
  ctx.bus.subscribe("viewer.phone:_:state", (frame) => sync(frame.value as PhoneState));
  void ctx.bus.request<PhoneState>("viewer.phone:_:state").then(sync).catch(() => undefined);
  return {
    type: "phone",
    icon: "bi-phone",
    title: "Phone",
    instances,
  };
}

export default definePlugin({
  id: "viewer.phone",
  name: "Phone",
  components: {
    phone: defineAsyncComponent(() => import("./PhonePane.vue")),
  },
  settings: defineAsyncComponent(() => import("./PhoneSettings.vue")),
  createDockProvider,
});
