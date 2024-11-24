import {
    CommandInteraction,
    PermissionFlagsBits,
    REST,
    Routes,
    SlashCommandBuilder,
  } from "discord.js";
  import { deployCommands } from "../commands.ts";
  
  const rest = new REST().setToken(Deno.env.get("DISCORD_TOKEN")!);


  export default {
    data: new SlashCommandBuilder()
      .setName("recycle-commands")
      .setDescription("Delete all commands and re-register them.")
      .setDefaultMemberPermissions(PermissionFlagsBits.Administrator),
  
    async execute(interaction: CommandInteraction) {
      await interaction.reply({content: 'Deleting all commands..', ephemeral: true});
      await rest.put(Routes.applicationCommands(Deno.env.get("DISCORD_APP_ID")!), {body: []})

      await interaction.editReply({content: 'Re-registering commands..'});
      await deployCommands();

      await interaction.editReply({content: 'Complete!'});

      await new Promise(resolve => setTimeout(resolve, 2000));
      await interaction.deleteReply();
    }
  };
  