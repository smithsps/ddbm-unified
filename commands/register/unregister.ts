import {
  CommandInteraction,
  PermissionFlagsBits,
  SlashCommandBuilder,
} from "discord.js";
import { LOG } from "../../logger.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";

const BOT_NOTIFY_ROLE = "bot-notify";

export default {
  data: new SlashCommandBuilder()
    .setName("unregister")
    .setDescription("Remove yourself from bot notifications.")
    .setDefaultMemberPermissions(PermissionFlagsBits.UseApplicationCommands),

  async execute(interaction: CommandInteraction) {
    const role = interaction.guild?.roles.cache.find((role) =>
      role.name === BOT_NOTIFY_ROLE
    );
    const member = interaction.guild?.members.cache.get(interaction.user.id);

    if (member && role) {
      await member.roles.remove(role);
      await interaction.reply({
        content: "You have been removed from notifications and #bot-commands.",
        ephemeral: true,
      });
    } else {
      LOG().error("Could not register user", interaction.user, member, role);
      await interaction.reply({
        content: "There was an unexpected error, you were not unregistered.",
        ephemeral: true,
      });
    }

    await sleepAndDeleteReply(interaction, 2000);
  },
};
