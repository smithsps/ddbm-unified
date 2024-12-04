import "jsr:@std/dotenv/load";
import { LOG } from "./logger.ts";
import { LevelName } from "jsr:@std/log";

export const CONFIG = {
  TOKEN: Deno.env.get("DISCORD_TOKEN")!,
  APP_ID: Deno.env.get("DISCORD_APP_ID")!,
  GUILD_ID: Deno.env.get("DISCORD_GUILD_ID")!,
  DISCORD_USER_ID: Deno.env.get("DISCORD_USER_ID")!,
  DISCORD_BOT_CHANNEL: Deno.env.get("DISCORD_BOT_CHANNEL")!,
  CONSOLE_LOG_LEVEL: Deno.env.get("CONSOLE_LOG_LEVEL")! as LevelName,
  FILE_LOG_LEVEL: Deno.env.get("FILE_LOG_LEVEL")! as LevelName,
};

export const checkConfig = () => {
  Object.keys(CONFIG).forEach((item) => {
    if (CONFIG[item as keyof typeof CONFIG] === undefined) {
      console.error(`${item} was not defined in .env! Exiting..`);
      Deno.exit(1);
    }
  });
};
