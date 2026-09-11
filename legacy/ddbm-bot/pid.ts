import { LOG } from "./logger.ts";

const PID_FILE = "./.pid";
const pid = Deno.pid.toString();

export const writePidFile = () => {
  try {
    LOG().info(`Started with PID: ${pid}`);
    Deno.writeTextFile(PID_FILE, pid, { mode: 0o664 });
  } catch (error) {
    LOG().error("Failed to create PID file", error);
  }
};

export const deletePidFile = () => {
  try {
    Deno.remove(PID_FILE);
  } catch (error) {
    LOG().error("PID File failed to delete", error);
  }
};
