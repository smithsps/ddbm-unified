import {
  CommandInteraction,
  Guild,
  MessageCreateOptions,
  MessagePayload,
  TextChannel,
} from "discord.js";
import { CONFIG } from "../../config.ts";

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

  await channel.send(message);
};
