<template>
      <el-pagination
        background
        layout="prev, pager, next, sizes, total"
        :total="logTotal"
        :page-size="searchParams.page_size"
        :current-page="searchParams.page"
        @size-change="changePageSize"
        @current-change="changePage"
        @prev-click="changePage"
        @next-click="changePage">
      </el-pagination>
      <el-table
        :data="logs"
        border
        ref="table"
        style="width: 100%">
        <el-table-column
          prop="id"
          label="ID">
        </el-table-column>
        <el-table-column
          prop="username"
          label="用户名">
        </el-table-column>
        <el-table-column
          prop="ip"
          label="登录IP">
        </el-table-column>
        <el-table-column
          label="登录时间"
          width="">
          <template #default="scope">
            {{ $formatTime(scope.row.created) }}
          </template>
        </el-table-column>
      </el-table>
</template>

<script>
import systemService from '../../api/system'
import listSearch from '../../utils/listSearch'
export default {
  name: 'login-log',
  mixins: [listSearch()],
  data () {
    return {
      logs: [],
      logTotal: 0,
      searchParams: {
        page_size: 20,
        page: 1
      }
    }
  },
  methods: {
    search () {
      systemService.loginLogList(this.listSearchApplied, (data) => {
        this.logs = data.data
        this.logTotal = data.total
      })
    }
  }
}
</script>
