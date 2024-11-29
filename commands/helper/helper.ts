import {
  CommandInteraction,
  Guild,
  MessageCreateOptions,
  MessagePayload,
  TextChannel,
} from "discord.js";
import { CONFIG } from "../../config.ts";
import { KV, KvKeyArea } from "../../db.ts";
import { RateLimit } from "../../models/tokens.ts";
import { LOG } from "../../logger.ts";
import tokenAdmin from "../token-admin/token-admin.ts";

export const sleepAndDeleteReply = async (
  interaction: CommandInteraction,
  time: number,
) => {
  await new Promise((resolve) => setTimeout(resolve, time));
  await interaction.deleteReply();
};

export const notifyBotChannel = async (
  guild: Guild,
  message: string | MessagePayload | MessageCreateOptions,
) => {
  const channel = guild.channels.cache.find((g) =>
    g.id === CONFIG.DISCORD_BOT_CHANNEL
  )! as TextChannel;

  channel.send(message);
};

export const incrementRateLimit = async (
  id: string,
  userId: string,
  amount: number = 1,
) => {
  const existing = await KV.get<RateLimit>([KvKeyArea.RATELIMIT, userId, id]);

  const getTodayExpiryTime = () => {
    const hour = 60 * 60 * 1000;

    let date = Date.parse(new Date().toISOString());
    date = date - (8 * hour); // Get current PST day
    date = date - date % (24 * hour); // Modulus to midnight
    date = date + hour * (8 + 24); //PST (UTC-8 + 24hours)

    // Result is now 12AM PST in UTC

    return date;
  };

  let rl = existing.value;
  if (rl) {
    rl.currentCount += amount;
  } else {
    rl = {
      id,
      userId,
      currentCount: amount,
      expireDate: getTodayExpiryTime(),
    };
  }

  LOG().debug("Setting ratelimit", rl);

  const r = await KV.atomic().check(existing).set(existing.key, rl).commit();

  if (!r.ok) {
    LOG().error(`Failed to save ratelimit for ${id}`, rl);
  }
};

export const checkRateLimit = async (
  id: string,
  userId: string,
  limit: number,
): Promise<boolean> => {
  const existing = await KV.get<RateLimit>([KvKeyArea.RATELIMIT, userId, id]);

  const rl = existing.value;
  if (!rl) {
    return true;
  }

  const utcNow = Date.parse(new Date().toISOString());

  if (rl.expireDate < utcNow) {
    KV.atomic().check(existing).delete(existing.key);
    return true;
  }

  if (rl.currentCount < limit) {
    return true;
  }

  return false;
};
