import "jsr:@std/dotenv/load";

export const CONFIG = {
  TOKEN: Deno.env.get("DISCORD_TOKEN")!,
  APP_ID: Deno.env.get("DISCORD_APP_ID")!,
  GUILD_ID: Deno.env.get("DISCORD_GUILD_ID")!,
  DISCORD_USER_ID: Deno.env.get("DISCORD_USER_ID")!,
  DISCORD_BOT_CHANNEL: Deno.env.get("DISCORD_BOT_CHANNEL")!,
};
