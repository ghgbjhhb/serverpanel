<template>
  <el-container style="height: 100vh">
    <el-aside width="200px">
      <el-menu router :default-active="$route.path">
        <el-menu-item index="/">Dashboard</el-menu-item>
        <el-menu-item index="/servers">Servers</el-menu-item>
        <el-menu-item index="/frp">FRP</el-menu-item>
      </el-menu>
    </el-aside>
    <el-main><router-view /></el-main>
  </el-container>
</template>
<script setup lang="ts">
</script>
