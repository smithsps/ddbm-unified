import { CommandInteraction } from "discord.js";

export const sleepAndDeleteReply = async (
  interaction: CommandInteraction,
  time: number,
) => {
  await new Promise((resolve) => setTimeout(resolve, 2000));
  await interaction.deleteReply();
};
