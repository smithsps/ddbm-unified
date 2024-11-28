const PID_FILE = './.pid';
const pid = Deno.pid.toString();

export const writePidFile = () => {
    try {
        const encoder = new TextEncoder();
        const data = encoder.encode(pid);
        Deno.writeFileSync(PID_FILE, data), { mode: 0o664 };
    } catch (error) {
        console.log(error);
    }
}

export const deletePidFile = () => {
    try {
        Deno.remove(PID_FILE);
    } catch (error) {
        console.log(error);
    }
}
