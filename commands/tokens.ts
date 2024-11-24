import {
  CommandInteraction,
  GuildMember,
  PermissionFlagsBits,
  SlashCommandBuilder,
} from "discord.js";

export default {
  data: new SlashCommandBuilder()
    .setName("token")
    .setDescription("Give a token to someone.")
    .addUserOption((option) =>
      option.setName("reciever").setDescription(
        "Select a person to recieve the tokens.",
      ).setRequired(true)
    )
    .setDefaultMemberPermissions(PermissionFlagsBits.UseApplicationCommands),

  async execute(interaction: CommandInteraction) {
    await interaction.reply(
      `${interaction.user.username}, who joined on ${
        (interaction.member as GuildMember)!.joinedAt
      }.`,
    );
  },
};
