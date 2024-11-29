import { ensureDirSync } from "https://deno.land/std@0.224.0/fs/mod.ts";
import * as log from "https://deno.land/std@0.224.0/log/mod.ts";

export const LOG = () => log.getLogger();

export const setupLogger = () => {
  ensureDirSync("./logs");

  log.setup({
    handlers: {
      console: new log.ConsoleHandler("DEBUG"),

      file: new log.RotatingFileHandler("INFO", {
        filename: "./logs/log.txt",
        formatter: log.formatters.jsonFormatter,
        maxBytes: 10485760, //10mb
        maxBackupCount: 10,
      }),
    },
    loggers: {
      default: {
        level: "DEBUG",
        handlers: ["console", "file"],
      },
    },
  });
};
