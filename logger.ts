import { ensureDirSync } from "jsr:@std/fs";
import * as log from "jsr:@std/log";
import { CONFIG } from "./config.ts";

export const LOG = () => log.getLogger();

export const setupLogger = () => {
  ensureDirSync("./logs");

  log.setup({
    handlers: {
      console: new log.ConsoleHandler(CONFIG.CONSOLE_LOG_LEVEL),

      file: new log.RotatingFileHandler(CONFIG.FILE_LOG_LEVEL, {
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
