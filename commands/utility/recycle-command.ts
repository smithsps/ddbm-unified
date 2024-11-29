import {
  CommandInteraction,
  PermissionFlagsBits,
  REST,
  Routes,
  SlashCommandBuilder,
} from "discord.js";
import ListOfCommands from "../commands.ts";
import { CONFIG } from "../../config.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";
import { LOG } from "../../logger.ts";

const rest = new REST().setToken(CONFIG.TOKEN);

export default {
  data: new SlashCommandBuilder()
    .setName("recycle-commands")
    .setDescription("Delete all commands and re-register them.")
    .setDefaultMemberPermissions(PermissionFlagsBits.Administrator),

  async execute(interaction: CommandInteraction) {
    await interaction.reply({
      content: "Re-registering commands..",
      ephemeral: true,
    });
    await deployCommands();

    await interaction.editReply({ content: "Complete!" });

    await sleepAndDeleteReply(interaction, 2000);
  },
};

const deployCommands = async () => {
  const commands = ListOfCommands.map((command) => command.data.toJSON());

  try {
    LOG().info(
      `Started refreshing ${commands.length} application (/) commands.`,
    );

    const data: unknown = await rest.put(
      Routes.applicationGuildCommands(CONFIG.APP_ID, CONFIG.GUILD_ID),
      { body: commands },
    );

    LOG().info(
      `Successfully reloaded ${
        (data as unknown[]).length
      } application (/) commands.`,
    );
  } catch (error) {
    console.error(error);
  }
};
